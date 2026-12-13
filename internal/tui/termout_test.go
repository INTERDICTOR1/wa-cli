package tui

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// lockedBuffer is a bytes.Buffer safe to read while others write to it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestTermOutDraw(t *testing.T) {
	var buf bytes.Buffer
	out := newTermOut(&buf)
	wrote, err := out.draw(newStopper(), "<", func(w io.Writer) error {
		_, err := io.WriteString(w, "picture")
		return err
	}, "!", ">")
	if !wrote || err != nil || buf.String() != "<picture>" {
		t.Errorf("draw: wrote=%v err=%v output %q, want <picture>", wrote, err, buf.String())
	}
}

func TestTermOutDrawStoppedBefore(t *testing.T) {
	var buf bytes.Buffer
	out := newTermOut(&buf)
	s := newStopper()
	s.stop()
	called := false
	wrote, err := out.draw(s, "<", func(io.Writer) error { called = true; return nil }, "!", ">")
	if wrote || err != nil || called || buf.Len() != 0 {
		t.Errorf("stopped before: wrote=%v err=%v called=%v output %q, want nothing at all", wrote, err, called, buf.String())
	}
}

func TestTermOutDrawStoppedHalfway(t *testing.T) {
	var buf bytes.Buffer
	out := newTermOut(&buf)
	s := newStopper()
	wrote, err := out.draw(s, "<", func(w io.Writer) error {
		if _, err := io.WriteString(w, "half"); err != nil {
			return err
		}
		s.stop()
		_, err := io.WriteString(w, "rest")
		return err
	}, "!", ">")
	if !wrote || !errors.Is(err, errDrawStopped) {
		t.Errorf("stopped halfway: wrote=%v err=%v, want true and errDrawStopped", wrote, err)
	}
	// The picture is closed (ended) before the tail, and nothing of it
	// comes after the stop.
	if got := buf.String(); got != "<half!>" {
		t.Errorf("output %q, want <half!>", got)
	}
}

func TestTermOutDrawErrors(t *testing.T) {
	boom := errors.New("boom")
	var buf bytes.Buffer
	out := newTermOut(&buf)
	wrote, err := out.draw(newStopper(), "<", func(io.Writer) error { return boom }, "!", ">")
	if !wrote || !errors.Is(err, boom) || buf.String() != "<>" {
		t.Errorf("failed write: wrote=%v err=%v output %q, want the error and <>", wrote, err, buf.String())
	}

	failing := newTermOut(errWriter{boom})
	wrote, err = failing.draw(newStopper(), "<", func(io.Writer) error { t.Error("write called after the head failed"); return nil }, "!", ">")
	if !wrote || !errors.Is(err, boom) {
		t.Errorf("failing terminal: wrote=%v err=%v", wrote, err)
	}
}

type errWriter struct{ err error }

func (e errWriter) Write([]byte) (int, error) { return 0, e.err }

// A frame Bubble Tea writes while a picture goes out waits for the end of
// the picture, instead of landing in the middle of its escape sequence.
func TestTermOutFrameWaitsForPicture(t *testing.T) {
	var buf lockedBuffer
	out := newTermOut(&buf)
	inPicture := make(chan struct{})
	frameDone := make(chan struct{})
	go func() {
		<-inPicture
		_, _ = out.WriteString("FRAME")
		close(frameDone)
	}()
	_, err := out.draw(newStopper(), "<", func(w io.Writer) error {
		_, _ = io.WriteString(w, "pic")
		close(inPicture)
		select {
		case <-frameDone:
			t.Error("a frame was written in the middle of the picture")
		case <-time.After(50 * time.Millisecond):
		}
		_, err := io.WriteString(w, "ture")
		return err
	}, "!", ">")
	if err != nil {
		t.Fatal(err)
	}
	<-frameDone
	if got := buf.String(); got != "<picture>FRAME" {
		t.Errorf("output %q, want <picture>FRAME", got)
	}
}

func TestTermOutWithoutTerminal(t *testing.T) {
	var none *termOut
	if n, err := none.WriteString("abc"); n != 3 || err != nil {
		t.Errorf("nil termOut: %d, %v", n, err)
	}
	if wrote, err := none.draw(newStopper(), "<", func(io.Writer) error { return errors.New("called") }, "!", ">"); wrote || err != nil {
		t.Errorf("nil termOut draw: %v, %v", wrote, err)
	}
	empty := newTermOut(nil)
	if n, err := empty.Write([]byte("abcd")); n != 4 || err != nil {
		t.Errorf("termOut without a writer: %d, %v", n, err)
	}
	if wrote, _ := empty.draw(newStopper(), "<", func(io.Writer) error { return nil }, "!", ">"); wrote {
		t.Error("termOut without a writer drew")
	}
}

func TestTermOutForProgram(t *testing.T) {
	var buf bytes.Buffer
	out := newTermOut(&buf)
	if w := out.forProgram(); w != io.Writer(out) {
		t.Errorf("for a buffer, forProgram = %T, want the termOut itself", w)
	}

	// A file stays a file to Bubble Tea, which reads the window size and
	// sets the console up through it; its writes still take the lock.
	f, err := os.CreateTemp(t.TempDir(), "tty")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fileOut := newTermOut(f)
	w := fileOut.forProgram()
	tf, ok := w.(interface {
		io.ReadWriteCloser
		Fd() uintptr
	})
	if !ok {
		t.Fatalf("forProgram = %T, which isn't a terminal file", w)
	}
	if tf.Fd() != f.Fd() {
		t.Errorf("Fd = %d, want the file's %d", tf.Fd(), f.Fd())
	}
	written := make(chan struct{})
	fileOut.mu.Lock()
	go func() {
		_, _ = tf.Write([]byte("frame"))
		close(written)
	}()
	select {
	case <-written:
		t.Error("a write went past the lock")
	case <-time.After(30 * time.Millisecond):
	}
	fileOut.mu.Unlock()
	<-written
	data, err := os.ReadFile(f.Name())
	if err != nil || string(data) != "frame" {
		t.Errorf("file holds %q (%v), want frame", data, err)
	}
}

func TestStopper(t *testing.T) {
	s := newStopper()
	if s.stopped() {
		t.Fatal("a new stopper is stopped")
	}
	select {
	case <-s.done():
		t.Fatal("done is closed before stop")
	default:
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); s.stop() }() // any number of times, from anywhere
	}
	wg.Wait()
	if !s.stopped() {
		t.Error("not stopped after stop")
	}
	<-s.done()
}

// A quit that never reaches Update (Bubble Tea's own, on SIGTERM or on a
// SIGINT sent with kill) still ends pictures before Bubble Tea gives the
// terminal back, before runUI's backstop (close) runs.
func TestQuitBySignalEndsPictures(t *testing.T) {
	for _, quit := range []tea.Msg{tea.QuitMsg{}, tea.InterruptMsg{}} {
		var buf lockedBuffer
		screen := newTermOut(&buf)
		p := tea.NewProgram(idleModel{}, tea.WithInput(nil), tea.WithOutput(screen),
			tea.WithoutSignalHandler(), endPicturesOnQuit(screen))
		go p.Send(quit)
		if _, err := p.Run(); err != nil && !errors.Is(err, tea.ErrInterrupted) {
			t.Fatal(err)
		}
		wrote, _ := screen.draw(newStopper(), "<", func(w io.Writer) error {
			_, err := io.WriteString(w, "picture")
			return err
		}, "!", ">")
		if wrote || strings.Contains(buf.String(), "picture") {
			t.Errorf("after %T a picture was still drawn: %q", quit, buf.String())
		}
	}
}

type idleModel struct{}

func (idleModel) Init() tea.Cmd                         { return nil }
func (m idleModel) Update(tea.Msg) (tea.Model, tea.Cmd) { return m, nil }
func (idleModel) View() string                          { return "" }
