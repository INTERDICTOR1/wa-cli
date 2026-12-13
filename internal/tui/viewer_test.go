package tui

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/codebyoketch/wa-cli/internal/termimg"
	"github.com/codebyoketch/wa-cli/internal/whatsapp"
)

// photoChat is a backend with one chat holding photos with the given IDs,
// the last one newest.
func photoChat(ids ...string) (*fakeBackend, []whatsapp.MessageView) {
	const jid = "1@s.whatsapp.net"
	be := newFake()
	be.chats = []whatsapp.ChatView{chat(jid, "Aisha Khan", 3), chat("3@s.whatsapp.net", "Bob", 1)}
	var photos []whatsapp.MessageView
	for _, id := range ids {
		v := text(jid, id, "Aisha Khan", "", false)
		v.Kind = whatsapp.KindImage
		photos = append(photos, v)
	}
	be.msgs[jid] = photos
	return be, photos
}

// askForPhoto opens the first chat, selects its newest message and presses
// Enter on it, as the user does to view a photo. The download Enter starts
// isn't run: tests deliver its result themselves.
func askForPhoto(t *testing.T, hn *harness) {
	t.Helper()
	hn.key(tea.KeyEnter) // open the chat
	hn.key(tea.KeyUp)    // select its newest message
	if hn.m.focus != focusMessages {
		t.Fatalf("no message selected: focus %d", hn.m.focus)
	}
	hn.m.Update(tea.KeyMsg{Type: tea.KeyEnter})
}

// viewerWith opens the photo viewer on the photo at path, as choosing a
// photo does, in a w x h terminal drawn on as tm says, and waits for the
// first drawing. Pictures go to the returned buffer.
func viewerWith(t *testing.T, tm termimg.Terminal, w, h int, path string) (*harness, *lockedBuffer) {
	t.Helper()
	be, photos := photoChat("P1")
	hn := newHarness(t, be, w, h)
	buf := &lockedBuffer{}
	hn.m.out = newTermOut(buf)
	hn.m.opts.Terminal = tm
	askForPhoto(t, hn)
	hn.wait = 5 * time.Second // a drawing: decoding, scaling, the wait for a blank frame
	hn.send(mediaSavedMsg{view: photos[0], path: path, purpose: purposeView})
	if hn.m.viewer == nil {
		t.Fatal("the viewer didn't open")
	}
	if hn.m.viewer.busy != nil {
		t.Fatal("the first drawing didn't finish")
	}
	return hn, buf
}

// viewerOn is viewerWith on a generated pw x ph photo.
func viewerOn(t *testing.T, tm termimg.Terminal, w, h, pw, ph int) (*harness, *lockedBuffer) {
	t.Helper()
	hn, buf := viewerWith(t, tm, w, h, writePhoto(t, t.TempDir(), "photo.jpg", pw, ph))
	if note := hn.m.viewer.note; note != "" {
		t.Fatalf("the photo wasn't drawn: %s", note)
	}
	return hn, buf
}

// runAll runs cmd and the commands it batches, returning their messages
// without feeding them to the model.
func runAll(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	if rv := reflect.ValueOf(msg); rv.Kind() == reflect.Slice && rv.Type().Elem() == cmdType {
		var out []tea.Msg
		for i := 0; i < rv.Len(); i++ {
			if c, ok := rv.Index(i).Interface().(tea.Cmd); ok {
				out = append(out, runAll(c)...)
			}
		}
		return out
	}
	return []tea.Msg{msg}
}

func caption(h *harness) string {
	lines := strings.Split(h.frame(), "\n")
	return lines[len(lines)-1]
}

func TestViewerZoomAndMove(t *testing.T) {
	hn, _ := viewerOn(t, termimg.Terminal{Protocol: termimg.Blocks}, 80, 24, 400, 300)
	v := hn.m.viewer
	if v.text == "" {
		t.Fatal("no picture in half-block mode")
	}
	if c := caption(hn); !strings.Contains(c, "400×300") || !strings.Contains(c, "blocks · fit") || strings.Contains(c, "loading") {
		t.Errorf("caption %q", c)
	}
	fitText := v.text

	hn.typeText("+")
	if v.plan.zoom != 2 || !strings.Contains(caption(hn), "×2") {
		t.Errorf("after +: zoom %v, caption %q", v.plan.zoom, caption(hn))
	}
	if v.text == fitText {
		t.Error("zooming in drew the same picture")
	}
	// Up to the most that shows anything new: 400 pixels on 80 columns
	// fill the screen at x6.52.
	hn.typeText("+")
	hn.typeText("+")
	hn.typeText("=")
	if v.plan.zoom < 6.5 || v.plan.zoom > 6.53 || !strings.Contains(caption(hn), "×6.5") {
		t.Errorf("zoomed all the way: zoom %v, caption %q", v.plan.zoom, caption(hn))
	}
	seq := v.seq
	hn.typeText("+")
	if v.seq != seq {
		t.Error("zooming past the limit drew again")
	}
	hn.typeText("-")
	if z := v.plan.zoom; z < 3.2 || z > 3.3 {
		t.Errorf("after -: zoom %v, want about 3.26", z)
	}

	// Moving around.
	cx := v.plan.cx
	hn.key(tea.KeyRight)
	if v.plan.cx <= cx {
		t.Errorf("right: centre %v, was %v", v.plan.cx, cx)
	}
	hn.typeText("h")
	if d := v.plan.cx - cx; d < -0.001 || d > 0.001 {
		t.Errorf("right then h: centre %v, want %v", v.plan.cx, cx)
	}
	hn.key(tea.KeyHome)
	if v.plan.crop.Min.Y != 0 {
		t.Errorf("home: crop %v, want the top", v.plan.crop)
	}
	hn.key(tea.KeyEnd)
	if v.plan.crop.Max.Y != 300 {
		t.Errorf("end: crop %v, want the bottom", v.plan.crop)
	}
	hn.key(tea.KeyPgUp)
	if v.plan.crop.Max.Y == 300 {
		t.Errorf("page up: crop %v, still at the bottom", v.plan.crop)
	}

	hn.typeText("0")
	if v.plan.zoom != 1 || v.text != fitText {
		t.Errorf("0: zoom %v, want the whole picture again", v.plan.zoom)
	}
	// Nothing to move at fit.
	seq = v.seq
	hn.key(tea.KeyLeft)
	hn.key(tea.KeyDown)
	if v.seq != seq {
		t.Error("moving the whole picture drew again")
	}

	hn.key(tea.KeyEsc)
	if hn.m.viewer != nil {
		t.Error("esc didn't close the viewer")
	}
}

func TestViewerFill(t *testing.T) {
	// A phone screenshot: tall and narrow.
	hn, _ := viewerOn(t, termimg.Terminal{Protocol: termimg.Blocks}, 80, 24, 300, 1000)
	v := hn.m.viewer
	hn.typeText("f")
	if v.plan.crop.Min.Y != 0 || v.plan.crop.Dx() != 300 || v.plan.box.Dx() != 80 {
		t.Errorf("fill a tall picture: crop %v box %v, want its top across the whole width", v.plan.crop, v.plan.box)
	}
	hn.typeText("f")
	if v.plan.zoom != 1 {
		t.Errorf("fill twice: zoom %v, want the whole picture", v.plan.zoom)
	}

	// A panorama: wide and low.
	hn, _ = viewerOn(t, termimg.Terminal{Protocol: termimg.Blocks}, 80, 24, 2000, 200)
	v = hn.m.viewer
	hn.typeText("f")
	if v.plan.crop.Min.X != 0 || v.plan.crop.Dy() != 200 || v.plan.box.Dy() != 23 {
		t.Errorf("fill a wide picture: crop %v box %v, want its left across the whole height", v.plan.crop, v.plan.box)
	}
}

func TestViewerMouse(t *testing.T) {
	hn, _ := viewerOn(t, termimg.Terminal{Protocol: termimg.Blocks}, 80, 24, 400, 300)
	v := hn.m.viewer
	wheel := func(b tea.MouseButton, ctrl, shift bool) {
		hn.send(tea.MouseMsg{Button: b, Action: tea.MouseActionPress, Ctrl: ctrl, Shift: shift})
	}
	seq := v.seq
	wheel(tea.MouseButtonWheelDown, false, false)
	if v.seq != seq {
		t.Error("the wheel moved a picture shown whole")
	}
	wheel(tea.MouseButtonWheelUp, true, false)
	if v.plan.zoom != 2 {
		t.Fatalf("ctrl+wheel up: zoom %v, want 2", v.plan.zoom)
	}
	cy := v.plan.cy
	wheel(tea.MouseButtonWheelDown, false, false)
	if v.plan.cy <= cy {
		t.Errorf("wheel down: centre %v, was %v", v.plan.cy, cy)
	}
	cx := v.plan.cx
	wheel(tea.MouseButtonWheelDown, false, true)
	if v.plan.cx <= cx {
		t.Errorf("shift+wheel down: centre %v, was %v", v.plan.cx, cx)
	}
	hn.send(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	if hn.m.viewer == nil {
		t.Error("a mouse release closed the viewer")
	}
}

// Asking for a drawing while one runs stops that one, and draws again once
// it has stopped; a stale answer changes nothing.
func TestViewerDrawsOneAtATime(t *testing.T) {
	hn, _ := viewerOn(t, termimg.Terminal{Protocol: termimg.Blocks}, 80, 24, 400, 300)
	v, m := hn.m.viewer, hn.m
	first := v.request(m, false)
	running := v.busy
	if running == nil {
		t.Fatal("no drawing started")
	}
	if cmd := v.request(m, false); cmd != nil {
		t.Fatal("a second drawing started while one runs")
	}
	if !v.pending || !running.stopped() {
		t.Fatalf("pending=%v, running one stopped=%v", v.pending, running.stopped())
	}
	var next tea.Cmd
	for _, msg := range runAll(first) {
		if d, ok := msg.(viewerDrawnMsg); ok {
			stale := d
			stale.seq--
			if cmd := v.drawn(m, stale); cmd != nil || v.busy != running {
				t.Error("an answer from an older drawing was taken")
			}
			next = v.drawn(m, d)
		}
	}
	if next == nil || v.busy == nil || v.busy == running || v.pending {
		t.Fatalf("after the stopped drawing: next=%v busy=%v pending=%v", next != nil, v.busy != nil, v.pending)
	}
	hn.exec(next)
	if v.busy != nil || v.text == "" || v.note != "" {
		t.Errorf("the second drawing didn't finish: busy=%v note=%q", v.busy != nil, v.note)
	}
}

// A drawing that only gets to run after the viewer has closed writes
// nothing: it would land on the chat screen.
func TestViewerClosedDrawsNothing(t *testing.T) {
	hn, buf := viewerOn(t, termimg.Terminal{Protocol: termimg.Sixel, FixedSixelCell: true}, 80, 24, 400, 300)
	if !strings.Contains(buf.String(), "\x1bP") {
		t.Fatal("no Sixel picture drawn")
	}
	v, m := hn.m.viewer, hn.m
	cmd := v.request(m, true)
	hn.key(tea.KeyEsc)
	before := len(buf.String())
	for _, msg := range runAll(cmd) {
		hn.send(msg)
	}
	if after := buf.String()[before:]; strings.Contains(after, "\x1bP") {
		t.Errorf("a closed viewer drew: %q", after[:min(len(after), 80)])
	}
}

func TestViewerKittyTakesTurns(t *testing.T) {
	known := termimg.Terminal{Protocol: termimg.Kitty, Replies: termimg.Replies{Answered: true, Kitty: true, CellW: 10, CellH: 20}}
	hn, buf := viewerOn(t, known, 80, 24, 1600, 1200)
	v := hn.m.viewer
	out := buf.String()
	if v.kittyShown != 1 || !strings.Contains(out, ",i=1,") || strings.Contains(out, "a=d") {
		t.Fatalf("first picture: shown id %d, output %q", v.kittyShown, out[:min(len(out), 120)])
	}
	if strings.Contains(out, ",c=") {
		t.Error("the cell size is known, but the picture was fitted into cells")
	}
	for _, want := range []struct{ shown, gone int }{{2, 1}, {1, 2}} {
		mark := len(buf.String())
		hn.typeText("+")
		out := buf.String()[mark:]
		del := strings.Index(out, termimg.KittyDelete(want.gone))
		show := strings.Index(out, ",i="+itoa(want.shown)+",")
		if v.kittyShown != want.shown || show < 0 || del < show {
			t.Errorf("next picture: shown id %d (want %d), new at %d, old one deleted at %d (want after it)", v.kittyShown, want.shown, show, del)
		}
	}
	mark := len(buf.String())
	hn.key(tea.KeyEsc)
	if !strings.Contains(buf.String()[mark:], termimg.KittyDeleteAll) {
		t.Error("closing left the Kitty pictures in the terminal")
	}

	// A guessed cell size: the terminal fits the picture into cells.
	_, buf = viewerOn(t, termimg.Terminal{Protocol: termimg.Kitty}, 80, 24, 1600, 1200)
	if out := buf.String(); !strings.Contains(out, ",c=") || !strings.Contains(out, ",r=") {
		t.Errorf("unknown cell size, but no c= and r=: %q", out[:min(len(out), 120)])
	}
}

func TestViewerModes(t *testing.T) {
	hn, buf := viewerOn(t, termimg.Terminal{Protocol: termimg.Kitty}, 80, 24, 400, 300)
	v := hn.m.viewer
	want := []termimg.Protocol{termimg.Blocks, termimg.Sixel, termimg.ITerm, termimg.Kitty}
	for i, p := range want {
		mark := len(buf.String())
		hn.typeText("m")
		if v.proto != p || !strings.Contains(caption(hn), p.String()+" · fit") {
			t.Errorf("m #%d: mode %v, caption %q; want %v", i+1, v.proto, caption(hn), p)
		}
		if i == 0 && !strings.Contains(buf.String()[mark:], termimg.KittyDeleteAll) {
			t.Error("leaving Kitty mode left its picture in the terminal")
		}
		if v.note != "" {
			t.Errorf("mode %v: %s", p, v.note)
		}
	}
}

func TestViewerResize(t *testing.T) {
	hn, _ := viewerOn(t, termimg.Terminal{Protocol: termimg.Blocks}, 80, 24, 400, 300)
	v := hn.m.viewer
	box := v.plan.box
	hn.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	if v.plan.box == box || v.plan.box.Dy() != 39 {
		t.Errorf("after a resize: box %v, was %v", v.plan.box, box)
	}
	hn.frame() // fits the new size
}

func TestViewerCaptionFits(t *testing.T) {
	v := &viewer{
		msg:   text("1@s.whatsapp.net", "P1", "Aisha Khan", "", false),
		proto: termimg.Sixel,
		info:  termimg.Info{Width: 1600, Height: 1000, Size: 245 << 10},
	}
	v.msg.HD = true
	for width := 1; width <= 160; width++ {
		c := v.caption(width)
		if w := ansi.StringWidth(c); w > width {
			t.Fatalf("width %d: caption is %d wide: %q", width, w, c)
		}
		// Hints go in dropOrder: one missing means all before it are.
		for i, h := range dropOrder {
			if strings.Contains(c, h) {
				continue
			}
			for _, earlier := range dropOrder[:i] {
				if strings.Contains(c, earlier) {
					t.Errorf("width %d: %q dropped before %q: %q", width, h, earlier, c)
				}
			}
		}
	}
	c := v.caption(110)
	for _, want := range []string{"Aisha Khan", "1600×1000", "HD", "sixel · fit", "+/- zoom", "esc close"} {
		if !strings.Contains(c, want) {
			t.Errorf("at 110 columns the caption lacks %q: %q", want, c)
		}
	}
	if c := v.caption(200); !strings.Contains(c, "m mode") || !strings.Contains(c, "s save") {
		t.Errorf("wide caption without every key: %q", c)
	}
	v.busy = newStopper()
	if c := v.caption(200); !strings.Contains(c, "loading…") {
		t.Errorf("caption while drawing: %q", c)
	}
}

// A photo the viewer can't decode says so, and offers to open it elsewhere.
func TestViewerBrokenPhoto(t *testing.T) {
	path := writePhoto(t, t.TempDir(), "photo.jpg", 40, 30)
	if err := os.Truncate(path, 100); err != nil {
		t.Fatal(err)
	}
	hn, _ := viewerWith(t, termimg.Terminal{Protocol: termimg.Blocks}, 80, 24, path)
	if !strings.Contains(hn.m.viewer.note, "press o") {
		t.Errorf("broken photo: note %q", hn.m.viewer.note)
	}
	if f := hn.frame(); !strings.Contains(f, "Couldn't show this photo") {
		t.Errorf("frame doesn't say what went wrong:\n%s", f)
	}
}

// A download can take a while: the viewer opens when it is done only if
// the user still waits for that photo, where they asked for it.
func TestViewerOpensOnlyWhenStillWanted(t *testing.T) {
	path := writePhoto(t, t.TempDir(), "photo.jpg", 40, 30)
	arrived := func(hn *harness, v whatsapp.MessageView, err error) {
		if err == nil {
			hn.wait = 5 * time.Second // the viewer may draw
		}
		hn.send(mediaSavedMsg{view: v, path: path, purpose: purposeView, err: err})
		hn.wait = 0
	}

	t.Run("still waiting", func(t *testing.T) {
		be, photos := photoChat("P1")
		hn := newHarness(t, be, 80, 24)
		askForPhoto(t, hn)
		if hn.m.status != loadingPhoto {
			t.Errorf("status %q while the photo downloads", hn.m.status)
		}
		arrived(hn, photos[0], nil)
		if hn.m.viewer == nil {
			t.Fatal("the viewer didn't open")
		}
		if hn.m.status != "" || hn.m.wantPhoto != "" {
			t.Errorf("status %q, wanted %q after opening", hn.m.status, hn.m.wantPhoto)
		}
	})

	for _, tt := range []struct {
		name    string
		moveOn  func(hn *harness)
		arrives int // which photo's download finishes
	}{
		{"back to writing", func(hn *harness) { hn.key(tea.KeyEsc) }, 1},
		{"off to the chat list", func(hn *harness) { hn.key(tea.KeyTab) }, 1},
		{"help open", func(hn *harness) { hn.key(tea.KeyF1) }, 1},
		{"another photo asked for since", func(hn *harness) {
			hn.key(tea.KeyUp) // the older photo
			hn.m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			be, photos := photoChat("P0", "P1")
			hn := newHarness(t, be, 80, 24)
			askForPhoto(t, hn)
			tt.moveOn(hn)
			arrived(hn, photos[tt.arrives], nil)
			if hn.m.viewer != nil {
				t.Fatal("the viewer opened after the user moved on")
			}
			if hn.m.status == loadingPhoto {
				t.Error("the status line still says the photo is loading")
			}
		})
	}

	t.Run("the newer request still opens", func(t *testing.T) {
		be, photos := photoChat("P0", "P1")
		hn := newHarness(t, be, 80, 24)
		askForPhoto(t, hn) // P1
		hn.key(tea.KeyUp)  // P0
		hn.m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		arrived(hn, photos[1], nil) // P1, no longer wanted
		if hn.m.viewer != nil {
			t.Fatal("the older request opened the viewer")
		}
		arrived(hn, photos[0], nil)
		if hn.m.viewer == nil || hn.m.viewer.msg.ID != "P0" {
			t.Fatal("the photo asked for last didn't open")
		}
	})

	t.Run("a failed download no longer wanted says nothing", func(t *testing.T) {
		be, photos := photoChat("P1")
		hn := newHarness(t, be, 80, 24)
		askForPhoto(t, hn)
		hn.key(tea.KeyEsc)
		arrived(hn, photos[0], errors.New("download failed"))
		if hn.m.statusErr {
			t.Errorf("error shown after the user moved on: %q", hn.m.status)
		}
		askForPhoto(t, hn)
		arrived(hn, photos[0], errors.New("download failed"))
		if !hn.m.statusErr || hn.m.viewer != nil {
			t.Errorf("a failed download still wanted: status %q (error %v)", hn.m.status, hn.m.statusErr)
		}
	})
}
