package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/codebyoketch/wa-cli/internal/termimg"
)

// cellLayout is how the viewer sizes pictures in a drawing mode: the size of a
// cell in the units the picture is drawn in, and how far it may be blown up.
type cellLayout struct {
	cw, ch int
	// known: the cell size is the real one, not a guess.
	known bool
	// maxScale is the most screen pixels a picture pixel may cover in
	// each direction: zooming further shows nothing new.
	maxScale float64
}

func viewLayout(proto termimg.Protocol, t termimg.Terminal, tty *os.File) cellLayout {
	if proto == termimg.Blocks {
		// A cell holds two pixels, one above the other.
		return cellLayout{cw: 1, ch: 2, known: true, maxScale: 1}
	}
	cw, ch, known := t.CellSize(proto, tty)
	return cellLayout{cw: cw, ch: ch, known: known, maxScale: 2}
}

// planFor is planView for a picture described by info, drawn with proto.
func planFor(info termimg.Info, proto termimg.Protocol, t termimg.Terminal, l cellLayout, cols, rows int, zoom, cx, cy float64) viewPlan {
	pw, ph := uprightSize(info)
	p := planView(pw, ph, cols, rows, l.cw, l.ch, zoom, cx, cy, l.maxScale)
	switch proto {
	case termimg.Sixel:
		// A Sixel picture is drawn in bands six pixels high. The last band
		// must stay inside the area: a picture reaching past the bottom
		// line would scroll the whole screen.
		maxW, maxH := cols*l.cw, rows*l.ch/6*6
		if mw, mh := t.SixelMax(); mw > 0 && mh > 0 {
			maxW, maxH = min(maxW, mw), min(maxH, mh)
		}
		p.limit(maxW, maxH, cols, rows, l.cw, l.ch)
	case termimg.ITerm:
		// iTerm2 cuts pictures off at 255 rows.
		if rows > iTermMaxRows {
			p.limit(cols*l.cw, iTermMaxRows*l.ch, cols, rows, l.cw, l.ch)
		}
	}
	if proto == termimg.Sixel || (proto == termimg.Kitty && l.known) {
		// Drawn pixel for pixel, so the picture sent is the picture on
		// screen: it must be no bigger than maxDrawPixels, and the box and
		// centring must be planned for the size it really has.
		if px := float64(p.w) * float64(p.h); px > maxDrawPixels {
			f := math.Sqrt(maxDrawPixels / px)
			p.limit(max(1, int(float64(p.w)*f)), max(1, int(float64(p.h)*f)), cols, rows, l.cw, l.ch)
		}
	}
	if (proto == termimg.Kitty || proto == termimg.ITerm) && !l.known {
		// The terminal stretches the picture over whole cells.
		p.fitCells(cols, rows, l.cw, l.ch)
	}
	return p
}

const (
	// iTermMaxRows is the most rows iTerm2 shows of a picture.
	iTermMaxRows = 255
	// iTermMaxSide is the widest and tallest picture iTerm2 takes
	// (3.7.8 and later refuse bigger ones).
	iTermMaxSide = 8192
)

// uprightSize is the size of the picture info describes once turned
// upright: EXIF orientations 5 to 8 swap width and height.
func uprightSize(info termimg.Info) (w, h int) {
	if info.Orientation >= 5 && info.Orientation <= 8 {
		return info.Height, info.Width
	}
	return info.Width, info.Height
}

// keepLimit is the largest decoded picture the viewer keeps while it is
// open, so that zooming and moving around needn't decode the file again.
// A WhatsApp photo is 1600 pixels across (3.8 MB decoded), an HD one 4096
// (19 MB); together with the RAM the app idles at, that stays within its
// 100 MB budget.
const keepLimit = 24 << 20

// viewBudget is how much memory decoding a photo may take in this process
// (a variable, so tests can make photos "too big").
var viewBudget int64 = termimg.DefaultBudget

// maxDrawPixels bounds a picture sent to the terminal (32 MB as RGBA): the
// size of a 4K screen and then some.
const maxDrawPixels = 8 << 20

// renderMu makes drawings decode one at a time: a photo still being
// decoded for a viewer that was just closed must be done before the next
// one starts, or the two together could pass the memory budget.
var renderMu sync.Mutex

// drawJob is one drawing of the photo: everything the work in the
// background needs, copied, so that it shares nothing with the model but
// the terminal, and the kept picture, which is only ever read.
type drawJob struct {
	v          *viewer // whose drawing: the answer goes back to it
	seq        int
	path       string
	proto      termimg.Protocol
	term       termimg.Terminal
	tty        *os.File
	colors     termimg.Colors
	cols, rows int // the area for the picture, in cells
	zoom       float64
	cx, cy     float64
	info       termimg.Info // known from an earlier drawing, or zero
	pic        image.Image  // the decoded upright picture from an earlier drawing, or nil
	kittyID    int          // the Kitty image id to draw under
	kittyOld   int          // the Kitty image id on screen, deleted once the new one is shown
	out        *termOut
	stop       *stopper
	ctx        context.Context
}

type viewerDrawnMsg struct {
	v       *viewer
	seq     int
	proto   termimg.Protocol
	info    termimg.Info
	plan    viewPlan
	kittyID int
	text    string      // the picture as half blocks
	pic     image.Image // the decoded upright picture, if worth keeping
	wrote   bool        // something was written to the terminal
	done    bool        // the whole picture was drawn
	err     error
}

func (j drawJob) cmd() tea.Cmd { return j.run }

func (j drawJob) run() tea.Msg {
	// Counted from here, not from when the drawing was asked for: after a
	// screen clear this runs only once Bubble Tea has taken the clear in,
	// however far behind its event loop was (see waitForBlankFrame).
	started := time.Now()
	msg := viewerDrawnMsg{v: j.v, seq: j.seq, proto: j.proto, info: j.info, kittyID: j.kittyID}
	// Decoded and scaled pixels are garbage once this returns: hand the
	// memory back to the OS rather than sitting on it.
	defer debug.FreeOSMemory()

	if msg.info.Width == 0 {
		info, err := termimg.Probe(j.path)
		if err != nil {
			msg.err = err
			return msg
		}
		msg.info = info
	}
	l := viewLayout(j.proto, j.term, j.tty)
	plan := planFor(msg.info, j.proto, j.term, l, j.cols, j.rows, j.zoom, j.cx, j.cy)
	msg.plan = plan
	head := fmt.Sprintf("\x1b7\x1b[%d;%dH", plan.box.Min.Y+1, plan.box.Min.X+1)
	const tail = "\x1b8"

	// writeITerm sends an iTerm picture: sized in pixels where the cell's
	// size in pixels is known, which iTerm2 then shows pixel for pixel;
	// otherwise in cells, which the terminal fits the picture into. In
	// cells only one side is given, the other left to the terminal, which
	// keeps the picture's shape with the real cell shape (WezTerm ignores
	// a height given with a width anyway): the height when the picture is
	// as tall as its box allows, or nearly (see heightLimited), so it
	// can't come out taller and scroll the screen.
	writeITerm := func(w io.Writer, r io.Reader, size int64) error {
		name := filepath.Base(j.path)
		if l.known {
			return termimg.WriteITermPixels(w, r, size, name, plan.w, plan.h)
		}
		if heightLimited(plan.w, plan.h, j.cols, j.rows, l.cw, l.ch) { // as in fitCells
			return termimg.WriteITerm(w, r, size, name, 0, plan.box.Dy())
		}
		return termimg.WriteITerm(w, r, size, name, plan.box.Dx(), 0)
	}

	// iTerm2 and WezTerm decode files themselves, at the screen's full
	// resolution: hand them the photo as it is when it is shown whole and
	// is a format, orientation and size every such terminal gets right.
	if j.proto == termimg.ITerm && plan.zoom == 1 && msg.info.Orientation <= 1 &&
		(msg.info.Format == "jpeg" || msg.info.Format == "png" || msg.info.Format == "gif") &&
		msg.info.Width <= iTermMaxSide && msg.info.Height <= iTermMaxSide {
		f, err := os.Open(j.path)
		if err != nil {
			msg.err = err
			return msg
		}
		defer f.Close()
		waitForBlankFrame(started)
		msg.wrote, msg.err = j.out.draw(j.stop, head, func(w io.Writer) error {
			return writeITerm(w, f, msg.info.Size)
		}, "\a", tail)
		msg.done = msg.wrote && msg.err == nil
		return msg
	}

	rw, rh := plan.w, plan.h
	if (j.proto == termimg.ITerm || j.proto == termimg.Kitty) && !l.known {
		// The terminal fits the picture into its cells itself. Give it up
		// to twice the pixels (never more than the photo has), so it stays
		// sharp on a screen with more pixels than guessed.
		rw, rh = termimg.Fit(plan.crop.Dx(), plan.crop.Dy(), 2*plan.w, 2*plan.h)
	}
	if int64(rw)*int64(rh) > maxDrawPixels {
		// Only where the terminal scales the picture to its box (planFor
		// already keeps pictures drawn pixel for pixel this small).
		f := math.Sqrt(float64(maxDrawPixels) / (float64(rw) * float64(rh)))
		rw, rh = max(1, int(float64(rw)*f)), max(1, int(float64(rh)*f))
	}
	if j.proto == termimg.ITerm && max(rw, rh) > iTermMaxSide {
		rw, rh = termimg.Fit(rw, rh, iTermMaxSide, iTermMaxSide)
	}
	img, keep, err := j.render(plan.crop, rw, rh)
	msg.pic = keep
	if err != nil {
		msg.err = err
		return msg
	}

	if j.proto == termimg.Blocks {
		msg.text = termimg.HalfBlocksIn(img, plan.box.Dx(), plan.box.Dy(), j.colors)
		msg.done = true
		return msg
	}

	var write func(io.Writer) error
	var ended string // closes a picture cut short
	switch j.proto {
	case termimg.Kitty:
		cols, rows := 0, 0
		if !l.known {
			cols, rows = plan.box.Dx(), plan.box.Dy()
		}
		write = func(w io.Writer) error {
			if err := termimg.WriteKittyCells(w, img, j.kittyID, cols, rows); err != nil {
				return err
			}
			if j.kittyOld > 0 {
				_, err := io.WriteString(w, termimg.KittyDelete(j.kittyOld))
				return err
			}
			return nil
		}
		// End the escape it stopped in, end the transfer (the terminal
		// would take the next picture for more of this one), and delete
		// what arrived of it.
		ended = "\x1b\\\x1b_Gm=0,q=2;\x1b\\" + termimg.KittyDelete(j.kittyID)
	case termimg.ITerm:
		data, err := encodeForITerm(img)
		if err != nil {
			msg.err = err
			return msg
		}
		write = func(w io.Writer) error {
			return writeITerm(w, bytes.NewReader(data), int64(len(data)))
		}
		ended = "\a"
	default:
		write = func(w io.Writer) error { return termimg.WriteSixel(w, img, j.term.SixelColors()) }
		ended = "\x1b\\"
	}
	waitForBlankFrame(started)
	msg.wrote, msg.err = j.out.draw(j.stop, head, write, ended, tail)
	msg.done = msg.wrote && msg.err == nil
	return msg
}

// render returns the crop of the picture scaled to w x h: from the picture
// kept by an earlier drawing, otherwise from the file, and in a separate
// process (see RenderImage) when the file is too big to decode within this
// one's memory budget. keep is the decoded picture, when it is small enough
// to keep for the next drawing.
func (j drawJob) render(crop image.Rectangle, w, h int) (img *image.RGBA, keep image.Image, err error) {
	if j.pic != nil {
		return termimg.Scale(cropped(j.pic, crop), w, h), j.pic, nil
	}
	renderMu.Lock()
	defer renderMu.Unlock()
	if j.stop.stopped() {
		return nil, nil, errDrawStopped
	}
	pic, info, err := termimg.Load(j.path, viewBudget)
	if errors.Is(err, termimg.ErrTooLarge) {
		ctx, cancel := context.WithCancel(j.ctx)
		defer cancel()
		go func() {
			select {
			case <-j.stop.done():
				cancel()
			case <-ctx.Done():
			}
		}()
		img, err := renderElsewhere(ctx, j.path, crop, w, h)
		if err != nil && j.stop.stopped() {
			err = errDrawStopped
		}
		return img, nil, err
	}
	if err != nil {
		return nil, nil, err
	}
	pic = termimg.Orient(pic, info.Orientation)
	img = termimg.Scale(cropped(pic, crop), w, h)
	if termimg.MemSize(pic) <= keepLimit {
		keep = pic
	}
	return img, keep, nil
}

// cropped is the part r of img, or all of img if r doesn't cut into it.
func cropped(img image.Image, r image.Rectangle) image.Image {
	if part := termimg.Crop(img, r); part != nil {
		return part
	}
	return img
}

// encodeForITerm encodes a rendered picture for the iTerm protocol: JPEG,
// which is small, unless it has transparency, which only PNG keeps.
func encodeForITerm(img *image.RGBA) ([]byte, error) {
	if img.Opaque() {
		return termimg.EncodeJPEG(img, 92)
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// waitForBlankFrame gives Bubble Tea time to paint the viewer's frame (it
// paints at 60 frames a second) before the picture is drawn over it;
// otherwise that paint, coming after, would wipe the picture.
func waitForBlankFrame(started time.Time) {
	if d := 120*time.Millisecond - time.Since(started); d > 0 {
		time.Sleep(d)
	}
}
