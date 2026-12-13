package tui

import (
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/codebyoketch/wa-cli/internal/termimg"
)

// wroteAt records when the first byte reached the terminal.
type wroteAt struct {
	mu    sync.Mutex
	buf   lockedBuffer
	first time.Time
}

func (w *wroteAt) Write(p []byte) (int, error) {
	w.mu.Lock()
	if w.first.IsZero() && len(p) > 0 {
		w.first = time.Now()
	}
	w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *wroteAt) firstWrite() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.first
}

// isClear reports whether msgs hold Bubble Tea's clear-screen message.
func isClear(msgs []tea.Msg) bool {
	for _, msg := range msgs {
		if reflect.DeepEqual(msg, tea.ClearScreen()) {
			return true
		}
	}
	return false
}

// The wait for Bubble Tea to paint the cleared screen counts from when the
// drawing runs: Bubble Tea may take the clear in late, when its event loop
// is behind, and a picture drawn straight after it would be wiped by the
// repaint that follows a clear.
func TestViewerWaitsAfterTheClearItself(t *testing.T) {
	hn, _ := viewerOn(t, termimg.Terminal{Protocol: termimg.Sixel, FixedSixelCell: true}, 80, 24, 400, 300)
	v, m := hn.m.viewer, hn.m
	w := &wroteAt{}
	m.out = newTermOut(w)
	cmd := v.request(m, true)
	time.Sleep(200 * time.Millisecond) // the event loop is behind
	ran := time.Now()
	msgs := runAll(cmd)
	if !isClear(msgs) {
		t.Fatal("no screen clear before the picture")
	}
	first := w.firstWrite()
	if first.IsZero() {
		t.Fatal("nothing drawn")
	}
	if d := first.Sub(ran); d < 100*time.Millisecond {
		t.Errorf("the picture went out %v after the drawing ran, want the 120 ms wait for the blank frame", d)
	}
}

// Ctrl+C while a picture is on its way stops it: Bubble Tea doesn't wait
// for commands, so it would otherwise be drawn on the shell's screen.
func TestViewerQuitStopsTheDrawing(t *testing.T) {
	hn, buf := viewerOn(t, termimg.Terminal{Protocol: termimg.Sixel, FixedSixelCell: true}, 80, 24, 400, 300)
	v, m := hn.m.viewer, hn.m
	cmd := v.request(m, true)
	running := v.busy
	if _, quit := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC}); quit == nil {
		t.Fatal("Ctrl+C didn't quit")
	}
	if !running.stopped() {
		t.Error("quitting left the drawing running")
	}
	mark := len(buf.String())
	runAll(cmd)
	if after := buf.String()[mark:]; strings.Contains(after, "\x1bP") {
		t.Errorf("a picture was drawn after quitting: %q", after[:min(len(after), 60)])
	}

	// Kitty pictures outlive the screen they're on: quitting deletes them.
	known := termimg.Terminal{Protocol: termimg.Kitty, Replies: termimg.Replies{Answered: true, Kitty: true, CellW: 10, CellH: 20}}
	hn, buf = viewerOn(t, known, 80, 24, 400, 300)
	mark = len(buf.String())
	hn.m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if !strings.Contains(buf.String()[mark:], termimg.KittyDeleteAll) {
		t.Error("quitting left the Kitty picture in the terminal")
	}
}

// A note left by a failed drawing goes from the frame when the next
// drawing starts, so Bubble Tea repaints its line before the picture is
// drawn over it rather than after (which would erase that line of the
// picture); it comes back if the drawing fails again.
func TestViewerNoteGoesBeforeTheNextPicture(t *testing.T) {
	hn, _ := viewerOn(t, termimg.Terminal{Protocol: termimg.Sixel, FixedSixelCell: true}, 80, 24, 400, 300)
	v, m := hn.m.viewer, hn.m
	v.note = "Couldn't show this photo: signal: killed"
	cmd := v.request(m, false)
	if v.note != "" || strings.Contains(hn.frame(), "killed") {
		t.Error("the note is still in the frame while the next picture is drawn")
	}
	_ = cmd // not run: this drawing fails instead
	v.drawn(m, viewerDrawnMsg{v: v, seq: v.seq, proto: v.proto, err: errors.New("signal: killed")})
	if !strings.Contains(v.note, "killed") {
		t.Errorf("a failed drawing left no note: %q", v.note)
	}
}

// The window title isn't changed while the viewer is open (Bubble Tea
// writes it from its event loop, which would wait for the picture), and
// is brought up to date when the viewer closes.
func TestViewerHoldsTheTitle(t *testing.T) {
	hn, _ := viewerOn(t, termimg.Terminal{Protocol: termimg.Blocks}, 80, 24, 400, 300)
	m := hn.m
	before := m.titleN
	want := 1
	if before == 1 {
		want = 0
	}
	for i := range m.chats {
		m.chats[i].UnreadCount, m.chats[i].MarkedUnread, m.chats[i].Archived = 0, false, false
	}
	if want == 1 {
		m.chats[0].UnreadCount = 4
	}
	if cmd := m.titleCmd(); cmd != nil || m.titleN != before {
		t.Fatalf("the title changed while the viewer is open (titleN %d -> %d)", before, m.titleN)
	}
	hn.key(tea.KeyEsc)
	if m.viewer != nil || m.titleN != want {
		t.Errorf("after closing the viewer: titleN %d, want %d", m.titleN, want)
	}
}

// A smaller Sixel picture in the same cells clears the screen first:
// Sixel leaves alone the pixels it doesn't paint, so a strip of the old
// picture would stay. Windows Terminal, 46x10, a 3024x1080 photo: fitted
// it is 460x164, zoomed in 460x180, both over all 9 rows. (Small, so the
// drawings stay well inside the harness's time limit under -race.)
func TestViewerSmallerSixelClears(t *testing.T) {
	hn, _ := viewerOn(t, termimg.Terminal{Protocol: termimg.Sixel, FixedSixelCell: true}, 46, 10, 3024, 1080)
	v, m := hn.m.viewer, hn.m
	fit := v.plan
	hn.typeText("+")
	zoomed := v.plan
	if zoomed.box != fit.box || zoomed.h <= fit.h {
		t.Fatalf("the test needs the same box with a taller picture: fit %v %dx%d, zoomed %v %dx%d",
			fit.box, fit.w, fit.h, zoomed.box, zoomed.w, zoomed.h)
	}
	if !isClear(runAll(v.zoomBy(m, 0.5))) {
		t.Error("zooming out to a smaller picture in the same cells didn't clear the screen")
	}
}

// lastITermArgs is the arguments of the last iTerm picture in out.
func lastITermArgs(t *testing.T, out string) map[string]string {
	t.Helper()
	i := strings.LastIndex(out, "\x1b]1337;File=")
	if i < 0 {
		t.Fatalf("no iTerm picture: %q", out[:min(len(out), 80)])
	}
	head, _, _ := strings.Cut(out[i+len("\x1b]1337;File="):], ":")
	args := map[string]string{}
	for _, kv := range strings.Split(head, ";") {
		k, v, _ := strings.Cut(kv, "=")
		args[k] = v
	}
	return args
}

// A picture that fills the screen (f) is given its height even when it
// comes out a pixel short of the area's: WezTerm behind ConPTY answers a
// 9x19 cell, taken as 9x20, and given the width it would make the picture
// 52 rows tall on a 50-row screen.
func TestViewerITermFillGivesItsHeight(t *testing.T) {
	tm := termimg.Terminal{Protocol: termimg.ITerm, Replies: termimg.Replies{Answered: true, CellW: 9, CellH: 19}}
	hn, buf := viewerOn(t, tm, 160, 50, 1600, 1200)
	hn.typeText("f")
	if p := hn.m.viewer.plan; p.box.Dy() != 49 {
		t.Fatalf("filled plan %dx%d in %v, want all 49 rows", p.w, p.h, p.box)
	}
	if args := lastITermArgs(t, buf.String()); args["height"] != "49" || args["width"] != "auto" {
		t.Errorf("width=%s height=%s, want auto and 49", args["width"], args["height"])
	}
}

// With the cell size unknown, an iTerm picture is given one side in
// cells, the other left to the terminal: WezTerm ignores a height given
// with a width and works the height out from the width, which can come
// out taller than the rows left and scroll the screen.
func TestViewerITermInCellsGivesOneSide(t *testing.T) {
	tests := []struct {
		name         string
		pw, ph       int
		wantW, wantH string
	}{
		{"a portrait photo: its height", 1200, 1600, "auto", "23"},
		{"a wide one: its width", 3000, 500, "80", "auto"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, buf := viewerOn(t, termimg.Terminal{Protocol: termimg.ITerm}, 80, 24, tt.pw, tt.ph)
			out := buf.String()
			i := strings.Index(out, "\x1b]1337;File=")
			if i < 0 {
				t.Fatalf("no iTerm picture: %q", out[:min(len(out), 80)])
			}
			head, _, _ := strings.Cut(out[i+len("\x1b]1337;File="):], ":")
			args := map[string]string{}
			for _, kv := range strings.Split(head, ";") {
				k, v, _ := strings.Cut(kv, "=")
				args[k] = v
			}
			if args["width"] != tt.wantW || args["height"] != tt.wantH || args["doNotMoveCursor"] != "1" {
				t.Errorf("width=%s height=%s doNotMoveCursor=%s, want %s, %s and 1", args["width"], args["height"], args["doNotMoveCursor"], tt.wantW, tt.wantH)
			}
		})
	}
}

// Nothing but head and tail when a drawing is stopped before any of the
// picture got out: there is no escape sequence to end, and iTerm's ending
// (BEL) would ring the bell.
func TestTermOutNoEndingWithoutPicture(t *testing.T) {
	var buf lockedBuffer
	out := newTermOut(&buf)
	s := newStopper()
	_, err := out.draw(s, "<", func(w io.Writer) error {
		s.stop() // after draw's check, before the first byte
		_, err := io.WriteString(w, "picture")
		return err
	}, "\a", ">")
	if !errors.Is(err, errDrawStopped) || buf.String() != "<>" {
		t.Errorf("err %v, output %q; want errDrawStopped and <>", err, buf.String())
	}
}

// close cuts a picture being written short, ends it, and keeps everything
// after it off the terminal: Bubble Tea has handed the terminal back.
func TestTermOutClose(t *testing.T) {
	var buf lockedBuffer
	out := newTermOut(&buf)
	halfway, goOn := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := out.draw(newStopper(), "<", func(w io.Writer) error {
			if _, err := io.WriteString(w, "half"); err != nil {
				return err
			}
			close(halfway)
			<-goOn
			_, err := io.WriteString(w, "rest")
			return err
		}, "!", ">")
		done <- err
	}()
	<-halfway
	closed := make(chan struct{})
	go func() {
		out.close()
		close(closed)
	}()
	for !out.closed.Load() {
		time.Sleep(time.Millisecond)
	}
	close(goOn)
	if err := <-done; !errors.Is(err, errDrawStopped) {
		t.Errorf("the picture being written ended with %v, want errDrawStopped", err)
	}
	<-closed
	_, _ = out.WriteString("frame")
	if wrote, _ := out.draw(newStopper(), "<", func(w io.Writer) error { _, err := io.WriteString(w, "late"); return err }, "!", ">"); wrote {
		t.Error("a picture was drawn after close")
	}
	if got := buf.String(); got != "<half!>" {
		t.Errorf("output %q, want <half!> and nothing after it", got)
	}
}
