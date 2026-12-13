package tui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/codebyoketch/wa-cli/internal/msgstore"
	"github.com/codebyoketch/wa-cli/internal/termimg"
	"github.com/codebyoketch/wa-cli/internal/whatsapp"
)

// The photo viewer shows a picture as large and as sharp as the terminal
// can: with real pixels where the terminal has a graphics protocol (Sixel,
// Kitty, iTerm2), otherwise with half-block characters. It zooms (each step
// doubles), fills the screen with a tall or wide picture, and moves around
// a zoomed one.
//
// Pixels can't go through Bubble Tea, which only knows text. So while the
// viewer is open, View() returns an empty frame with a caption, and the
// picture is written straight to the terminal on top of it, under the lock
// Bubble Tea writes through (termOut), so that a frame can never land in
// the middle of a picture. Bubble Tea only repaints lines that change, and
// the empty frame doesn't, so the picture stays until the viewer closes
// and the screen is cleared. One drawing runs at a time; asking for
// another while one runs cuts that one short and draws again once it has
// stopped.
//
// Sharpness: a picture is scaled to the terminal's real pixels when they
// are known (see termimg.Terminal.CellSize), and terminals that scale
// pictures themselves are given more pixels than they need.
//
// Memory: the photo is downloaded to disk (never held in RAM whole),
// decoded only if it fits termimg.DefaultBudget (bigger ones are drawn by
// a short-lived child process, see RenderImage) and scaled down to the
// screen straight away. A decoded photo small enough is kept while the
// viewer is open, so zooming needn't decode it again.

type mediaPurpose int

const (
	purposeView mediaPurpose = iota // show in the viewer
	purposeOpen                     // open with the default app
	purposeSave                     // just keep the file
)

type mediaSavedMsg struct {
	view    whatsapp.MessageView
	path    string
	purpose mediaPurpose
	err     error
}

func saveMediaCmd(ctx context.Context, be Backend, v whatsapp.MessageView, dir string, purpose mediaPurpose) tea.Cmd {
	return func() tea.Msg {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return mediaSavedMsg{view: v, purpose: purpose, err: err}
		}
		path, err := be.SaveMedia(ctx, v.Message, dir)
		return mediaSavedMsg{view: v, path: path, purpose: purpose, err: err}
	}
}

// loadingPhoto is the status line while a photo for the viewer downloads.
const loadingPhoto = "Loading photo…"

// photoKey identifies the photo of msg: its chat and ID.
func photoKey(msg msgstore.Message) string { return msg.ChatJID + "/" + msg.ID }

// stillWanted reports whether the viewer should open for v now that it is
// downloaded: it is the photo last asked for, and the user is still where
// they asked for it, at the messages of its chat with nothing else open.
// A download can take a while, and a viewer appearing after the user has
// moved on would take over the screen, and the next key press with it.
func (m *model) stillWanted(v whatsapp.MessageView) bool {
	return m.wantPhoto != "" && m.wantPhoto == photoKey(v.Message) &&
		m.openJID == v.ChatJID && m.focus == focusMessages &&
		m.viewer == nil && m.overlay == nil && m.confirm == nil && m.prompt == nil && m.react == nil
}

func (m *model) mediaSaved(msg mediaSavedMsg) tea.Cmd {
	if msg.purpose == purposeView {
		wanted := m.stillWanted(msg.view)
		if photoKey(msg.view.Message) == m.wantPhoto {
			m.wantPhoto = ""
		}
		if !wanted {
			// The file stays on disk, so asking again opens it at once.
			if m.status == loadingPhoto {
				m.status = ""
			}
			return nil
		}
	}
	if msg.err != nil {
		return m.fail(msg.err)
	}
	switch msg.purpose {
	case purposeOpen:
		if !openable(msg.path) {
			return m.setStatus(notOpenedText(msg.path), true)
		}
		if err := launch(msg.path); err != nil {
			return m.fail(err)
		}
		return m.info("Opened " + filepath.Base(msg.path))
	case purposeSave:
		return m.info("Saved to " + msg.path)
	}
	m.status = ""
	m.viewer = &viewer{msg: msg.view, path: msg.path, proto: m.opts.Terminal.Protocol, zoom: 1, cx: 0.5, cy: 0.5}
	return m.viewer.request(m, true)
}

type viewer struct {
	msg   whatsapp.MessageView
	path  string
	proto termimg.Protocol

	// What is wanted on screen: see viewPlan.
	zoom, cx, cy float64

	info       termimg.Info    // from the first drawing; Width is 0 until then
	plan       viewPlan        // what the last finished drawing showed
	onScreen   image.Rectangle // the cells a picture was written to since the screen was cleared
	onScreenPx image.Point     // ...and its size in pixels
	pic        image.Image     // the decoded picture, kept to zoom without decoding again
	kittyShown int             // the Kitty image id on screen; 0 for none

	seq     int      // bumps on every drawing
	busy    *stopper // the drawing in progress, nil if none
	pending bool     // another drawing is wanted when it's done
	clear   bool     // ...which must clear the screen first

	text string // the picture as text (half-block mode)
	note string // why there's no picture, if so
}

// request asks for the picture to be drawn again as it is now wanted,
// clearing the screen first if clear. A drawing in progress is cut short,
// and the new one starts when it has stopped.
func (v *viewer) request(m *model, clear bool) tea.Cmd {
	v.clear = v.clear || clear
	if v.busy != nil {
		v.pending = true
		v.busy.stop()
		return nil
	}
	return v.start(m)
}

// start begins a drawing.
func (v *viewer) start(m *model) tea.Cmd {
	v.pending = false
	cols, rows := m.width, m.height-1 // the last line is the caption
	clear := v.clear || v.needsClear(m)
	v.clear = false
	var clearCmd tea.Cmd
	if clear {
		clearCmd = tea.ClearScreen
		v.onScreen, v.onScreenPx = image.Rectangle{}, image.Point{}
	}
	if v.proto != termimg.Blocks {
		// A note left by a drawing that failed is a line of the frame: it
		// must go now, so that line is repainted before the picture is
		// drawn over it, not after, which would erase that line of the
		// picture. It comes back if this drawing fails too.
		v.note, v.text = "", ""
	}
	if cols < 1 || rows < 1 {
		return clearCmd // no room for a picture
	}
	v.seq++
	v.busy = newStopper()
	kittyID := 0
	if v.proto == termimg.Kitty {
		// Two ids taking turns: the new picture goes up under one, then
		// the old one is deleted, so there is no gap between them.
		kittyID = 1
		if v.kittyShown == 1 {
			kittyID = 2
		}
	}
	job := drawJob{
		v: v, seq: v.seq, path: v.path, proto: v.proto,
		term: m.opts.Terminal, tty: m.opts.TTY, colors: m.opts.Colors,
		cols: cols, rows: rows, zoom: v.zoom, cx: v.cx, cy: v.cy,
		info: v.info, pic: v.pic, kittyID: kittyID, kittyOld: v.kittyShown,
		out: m.out, stop: v.busy, ctx: m.ctx,
	}
	if clear {
		return tea.Sequence(clearCmd, job.cmd())
	}
	return job.cmd()
}

// needsClear reports whether the next picture must start from a cleared
// screen: Sixel and iTerm2 pictures are part of the cells they cover, and
// one drawn over a different set of cells would leave part of the old one
// showing. A Sixel picture also leaves alone the pixels it doesn't paint,
// so one smaller than the last, even in the same cells, would leave a
// strip of it. (Kitty pictures are replaced by id, half blocks are text.)
func (v *viewer) needsClear(m *model) bool {
	if v.onScreen.Empty() || (v.proto != termimg.Sixel && v.proto != termimg.ITerm) {
		return false
	}
	p, ok := v.planNow(m)
	return !ok || p.box != v.onScreen ||
		(v.proto == termimg.Sixel && (p.w < v.onScreenPx.X || p.h < v.onScreenPx.Y))
}

// drawn takes in a finished drawing, and starts the next if one is wanted.
func (v *viewer) drawn(m *model, msg viewerDrawnMsg) tea.Cmd {
	if msg.seq != v.seq {
		return nil
	}
	v.busy = nil
	if msg.info.Width > 0 {
		v.info = msg.info
	}
	if msg.pic != nil {
		v.pic = msg.pic
	}
	if msg.proto == v.proto { // else the mode was switched meanwhile
		if msg.wrote && msg.proto != termimg.Kitty {
			v.onScreen, v.onScreenPx = msg.plan.box, image.Pt(msg.plan.w, msg.plan.h)
		}
		switch {
		case msg.done:
			v.plan, v.text, v.note = msg.plan, msg.text, ""
			if msg.proto == termimg.Kitty {
				v.kittyShown = msg.kittyID
			}
			if !v.pending {
				// Where the drawing ended up, a too-far move undone.
				v.zoom, v.cx, v.cy = msg.plan.zoom, msg.plan.cx, msg.plan.cy
			}
		case errors.Is(msg.err, errDrawStopped):
			// Cut short for a newer drawing.
		case errors.Is(msg.err, termimg.ErrTooLarge):
			v.text = ""
			v.note = "This photo is too large to draw here. Press o to open it in your image viewer."
		case msg.err != nil:
			v.text = ""
			v.note = "Couldn't show this photo: " + msg.err.Error() + " (press o to open it in your image viewer)"
		}
	}
	if v.pending {
		return v.start(m)
	}
	return nil
}

// planNow is what would be drawn now; ok is false until the picture's size
// is known (the first drawing finds it out).
func (v *viewer) planNow(m *model) (viewPlan, bool) {
	if v.info.Width <= 0 || v.info.Height <= 0 {
		return viewPlan{}, false
	}
	l := viewLayout(v.proto, m.opts.Terminal, m.opts.TTY)
	return planFor(v.info, v.proto, m.opts.Terminal, l, m.width, m.height-1, v.zoom, v.cx, v.cy), true
}

// show draws again after a change of zoom or position, if that changes
// what is on screen.
func (v *viewer) show(m *model) tea.Cmd {
	if p, ok := v.planNow(m); ok && v.busy == nil && p.same(v.plan) && v.note == "" {
		v.zoom, v.cx, v.cy = p.zoom, p.cx, p.cy
		return nil
	}
	return v.request(m, false)
}

// zoomBy zooms in (f > 1) or out (f < 1), keeping the middle where it is.
func (v *viewer) zoomBy(m *model, f float64) tea.Cmd {
	p, ok := v.planNow(m)
	if !ok {
		return nil
	}
	v.zoom = max(1, min(p.zoom*f, p.maxZoom))
	if v.zoom < 1.01 {
		v.zoom, v.cx, v.cy = 1, 0.5, 0.5
	} else {
		v.cx, v.cy = p.cx, p.cy
	}
	return v.show(m)
}

// fill zooms until the picture covers the screen, starting at its top (a
// tall picture, such as a screenshot) or its left (a wide one); from there,
// back to all of it.
func (v *viewer) fill(m *model) tea.Cmd {
	p, ok := v.planNow(m)
	if !ok {
		return nil
	}
	if p.zoom > 1 {
		v.zoom, v.cx, v.cy = 1, 0.5, 0.5
		return v.show(m)
	}
	l := viewLayout(v.proto, m.opts.Terminal, m.opts.TTY)
	pw, ph := uprightSize(v.info)
	aw, ah := float64(m.width*l.cw), float64(max(1, m.height-1)*l.ch)
	sx, sy := aw/float64(pw), ah/float64(ph)
	fit := min(1, sx, sy)
	v.zoom = min(max(sx, sy)/fit, p.maxZoom)
	if sx < sy {
		// Wider than the screen's shape: fill its height, from the left.
		v.cx, v.cy = 0, 0.5
	} else {
		// Taller: fill its width, from the top.
		v.cx, v.cy = 0.5, 0
	}
	return v.show(m)
}

// pan moves by dx, dy times the part of the picture on screen.
func (v *viewer) pan(m *model, dx, dy float64) tea.Cmd {
	p, ok := v.planNow(m)
	if !ok || p.zoom <= 1 {
		return nil
	}
	pw, ph := uprightSize(v.info)
	v.cx = clampFrac(p.cx + dx*float64(p.crop.Dx())/float64(pw))
	v.cy = clampFrac(p.cy + dy*float64(p.crop.Dy())/float64(ph))
	return v.show(m)
}

// moveTo moves to the top (cy 0) or bottom (cy 1) of a zoomed picture.
func (v *viewer) moveTo(m *model, cy float64) tea.Cmd {
	if p, ok := v.planNow(m); !ok || p.zoom <= 1 {
		return nil
	}
	v.cy = cy
	return v.show(m)
}

// view is the frame under the picture: empty lines and a caption. In
// half-block mode the picture itself is part of the frame.
func (v *viewer) view(m *model) string {
	rows := max(1, m.height-1)
	lines := make([]string, 0, m.height)
	if v.text != "" {
		pic := strings.Split(v.text, "\n")
		for i := 0; i < (rows-len(pic))/2; i++ {
			lines = append(lines, "")
		}
		for _, l := range pic {
			lines = append(lines, center(l, m.width))
		}
	} else if v.note != "" {
		for i := 0; i < rows/2; i++ {
			lines = append(lines, "")
		}
		lines = append(lines, center(statusStyle.Render(truncate(oneLine(v.note), m.width-2)), m.width))
	}
	for len(lines) < rows {
		lines = append(lines, "")
	}
	return strings.Join(lines[:rows], "\n") + "\n" + helpStyle.Render(v.caption(m.width))
}

// captionHints are the viewer's keys, as the caption lists them.
// dropOrder is the order they are left out in when the line is too narrow
// for all of them: "esc close" goes last.
var (
	captionHints = []string{"+/- zoom", "f fill", "arrows move", "m mode", "o open", "s save", "esc close"}
	dropOrder    = []string{"m mode", "s save", "f fill", "o open", "arrows move", "+/- zoom"}
)

// caption is the viewer's bottom line, at most width columns: about the
// photo, the drawing mode and zoom, and as many keys as fit. It changes
// only when a drawing starts or ends, never while a picture is being
// written (see termOut).
func (v *viewer) caption(width int) string {
	who := oneLine(v.msg.Sender)
	if v.msg.FromMe {
		who = "You"
	}
	parts := []string{who}
	if v.info.Width > 0 {
		w, h := uprightSize(v.info)
		parts = append(parts, itoa(w)+"×"+itoa(h))
	}
	if v.msg.HD {
		parts = append(parts, "HD")
	}
	if size := humanSize(uint64(v.info.Size)); size != "" {
		parts = append(parts, size)
	}
	if v.busy != nil {
		parts = append(parts, "loading…")
	}
	zoom := "fit"
	if v.plan.zoom > 1 {
		zoom = "×" + strconv.FormatFloat(math.Round(v.plan.zoom*10)/10, 'f', -1, 64)
	}
	about := strings.Join(parts, " · ") + "    " + v.proto.String() + " · " + zoom
	hints := slices.Clone(captionHints)
	line := func() string { return about + " · " + strings.Join(hints, " · ") }
	for _, drop := range dropOrder {
		if ansi.StringWidth(line()) <= width {
			break
		}
		hints = slices.DeleteFunc(hints, func(h string) bool { return h == drop })
	}
	return truncate(line(), width)
}

func (v *viewer) key(m *model, msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyUp:
		return v.pan(m, 0, -0.25)
	case tea.KeyDown:
		return v.pan(m, 0, 0.25)
	case tea.KeyLeft:
		return v.pan(m, -0.25, 0)
	case tea.KeyRight:
		return v.pan(m, 0.25, 0)
	case tea.KeyPgUp:
		return v.pan(m, 0, -0.9)
	case tea.KeyPgDown:
		return v.pan(m, 0, 0.9)
	case tea.KeyHome:
		return v.moveTo(m, 0)
	case tea.KeyEnd:
		return v.moveTo(m, 1)
	}
	switch keyText(msg) {
	case "+", "=":
		return v.zoomBy(m, 2)
	case "-", "_":
		return v.zoomBy(m, 0.5)
	case "0":
		return v.zoomBy(m, 0)
	case "f":
		return v.fill(m)
	case "h":
		return v.pan(m, -0.25, 0)
	case "j":
		return v.pan(m, 0, 0.25)
	case "k":
		return v.pan(m, 0, -0.25)
	case "l":
		return v.pan(m, 0.25, 0)
	case "m":
		// Next drawing mode. A mode the terminal doesn't understand shows
		// nothing (terminals ignore graphics they can't draw): press m again.
		v.forget(m)
		v.proto = (v.proto + 1) % 4
		return v.request(m, true)
	case "o":
		if openable(v.path) {
			if err := launch(v.path); err != nil {
				return m.fail(err)
			}
			return nil
		}
		// Sent as a photo, but not a type that is safe to hand over.
		return tea.Batch(tea.ClearScreen, v.close(m), m.setStatus(notOpenedText(v.path), true))
	case "s":
		dst, err := copyFile(v.path, m.opts.DownloadDir)
		closed := v.close(m)
		if err != nil {
			return tea.Batch(tea.ClearScreen, closed, m.fail(err))
		}
		return tea.Batch(tea.ClearScreen, closed, m.info("Saved to "+dst))
	}
	return tea.Batch(tea.ClearScreen, v.close(m))
}

// mouse: the wheel moves around a zoomed picture (sideways with Shift, or
// with a sideways wheel), and zooms with Ctrl where the terminal passes
// that on.
func (v *viewer) mouse(m *model, msg tea.MouseMsg) tea.Cmd {
	if msg.Action != tea.MouseActionPress {
		return nil
	}
	const step = 0.125
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		switch {
		case msg.Ctrl:
			return v.zoomBy(m, 2)
		case msg.Shift:
			return v.pan(m, -step, 0)
		}
		return v.pan(m, 0, -step)
	case tea.MouseButtonWheelDown:
		switch {
		case msg.Ctrl:
			return v.zoomBy(m, 0.5)
		case msg.Shift:
			return v.pan(m, step, 0)
		}
		return v.pan(m, 0, step)
	case tea.MouseButtonWheelLeft:
		return v.pan(m, -step, 0)
	case tea.MouseButtonWheelRight:
		return v.pan(m, step, 0)
	}
	return nil
}

// forget stops any drawing and removes what is on screen that a screen
// clear doesn't (Kitty keeps pictures until told to delete them), before
// the viewer closes or switches mode. The caller clears the screen.
func (v *viewer) forget(m *model) {
	if v.busy != nil {
		v.busy.stop() // before the delete below, which waits for it
	}
	if v.kittyShown > 0 || v.proto == termimg.Kitty {
		_, _ = m.out.WriteString(termimg.KittyDeleteAll)
	}
	v.kittyShown = 0
	v.onScreen, v.onScreenPx = image.Rectangle{}, image.Point{}
	v.plan = viewPlan{}
	v.text, v.note = "", ""
}

// close closes the viewer. The caller clears the screen and runs the
// command returned, which brings the window title up to date (it isn't
// changed while the viewer is open: see titleCmd).
func (v *viewer) close(m *model) tea.Cmd {
	v.forget(m)
	v.pic = nil
	m.viewer = nil
	go debug.FreeOSMemory() // the kept picture is garbage now
	return m.titleCmd()
}

// copyFile copies src into dir, returning the new path.
func copyFile(src, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, filepath.Base(src))
	if dst == src {
		return dst, nil
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return "", err
	}
	return dst, out.Close()
}

// --- clipboard pictures ---

type clipboardImageMsg struct {
	path string
	err  error
}

// pasteImageCmd saves the picture on the clipboard (a screenshot, a
// copied image) to a file so it can be attached. Terminals only paste
// text, so this asks the system directly; Windows only for now.
func pasteImageCmd(dir string) tea.Cmd {
	return func() tea.Msg {
		if runtime.GOOS != "windows" {
			return clipboardImageMsg{err: errors.New("pasting pictures from the clipboard is only supported on Windows")}
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return clipboardImageMsg{err: err}
		}
		path := filepath.Join(dir, "clipboard-"+time.Now().Format("20060102-150405")+".png")
		// The path goes in through the environment, not the script text,
		// so nothing in it can be read as PowerShell.
		script := `Add-Type -AssemblyName System.Windows.Forms,System.Drawing; ` +
			`$i=[System.Windows.Forms.Clipboard]::GetImage(); ` +
			`if($i){$i.Save($env:WA_CLIP_PATH,[System.Drawing.Imaging.ImageFormat]::Png); 'ok'}`
		cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-STA", "-Command", script)
		cmd.Env = append(os.Environ(), "WA_CLIP_PATH="+path)
		out, err := cmd.Output()
		if err != nil {
			return clipboardImageMsg{err: fmt.Errorf("reading the clipboard: %w", err)}
		}
		if !strings.Contains(string(out), "ok") {
			return clipboardImageMsg{err: errors.New("there's no picture on the clipboard")}
		}
		return clipboardImageMsg{path: path}
	}
}
