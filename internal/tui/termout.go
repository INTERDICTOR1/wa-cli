package tui

import (
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
)

// termOut is the terminal, shared by Bubble Tea and the photo viewer.
//
// Bubble Tea writes its frames through Write. The viewer writes a picture
// with draw, holding the same lock from the first byte to the last, so a
// frame can never land in the middle of a picture: that would end the
// picture's escape sequence early and spill the rest of it on screen as
// text.
type termOut struct {
	mu     sync.Mutex
	w      io.Writer   // nil: writes go nowhere (tests, and once closed)
	closed atomic.Bool // set by endPictures and close, without waiting for the lock
}

func newTermOut(w io.Writer) *termOut { return &termOut{w: w} }

// Write writes p in one piece, never in the middle of a picture.
func (t *termOut) Write(p []byte) (int, error) {
	if t == nil {
		return len(p), nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.w == nil {
		return len(p), nil
	}
	return t.w.Write(p)
}

// WriteString is Write for a string.
func (t *termOut) WriteString(s string) (int, error) { return t.Write([]byte(s)) }

// endPictures cuts short a picture being written and keeps any other from
// starting, while the program's own writes still go out: for when the
// program is about to give the terminal back.
func (t *termOut) endPictures() {
	if t != nil {
		t.closed.Store(true)
	}
}

// close is called once Bubble Tea has given the terminal back: it cuts
// short a picture still being written (one that was being decoded when
// the user quit, say), and makes every later write go nowhere, so no
// picture lands on the shell's screen after the app has left it.
func (t *termOut) close() {
	if t == nil {
		return
	}
	t.endPictures()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.w = nil
}

// forProgram is what to hand Bubble Tea as its output. Bubble Tea looks
// for a terminal file there, to read the window size and to set the
// terminal up (on Windows: to turn on escape sequences), so a terminal
// file is passed on as one, with only its writes going through the lock.
func (t *termOut) forProgram() io.Writer {
	if f, ok := t.w.(*os.File); ok {
		return lockedFile{t: t, f: f}
	}
	return t
}

// lockedFile is a terminal file whose writes go through termOut's lock.
// It has what Bubble Tea looks for in a terminal (term.File).
type lockedFile struct {
	t *termOut
	f *os.File
}

func (l lockedFile) Write(p []byte) (int, error) { return l.t.Write(p) }
func (l lockedFile) Read(p []byte) (int, error)  { return l.f.Read(p) }
func (l lockedFile) Close() error                { return l.f.Close() }
func (l lockedFile) Fd() uintptr                 { return l.f.Fd() }

// errDrawStopped ends a picture that is no longer wanted halfway.
var errDrawStopped = errors.New("drawing stopped")

// draw writes a picture: first head, then what write writes, then tail,
// all under the lock. Nothing at all is written if stop has been
// called by the time the lock is held, and write's output is cut short
// (its writes fail with errDrawStopped) as soon as it is. A picture cut
// short is closed with ended, which must end whatever escape sequence it
// was in the middle of, before tail. wrote reports whether anything was
// written.
func (t *termOut) draw(s *stopper, head string, write func(io.Writer) error, ended, tail string) (wrote bool, err error) {
	if t == nil {
		return false, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if s.stopped() || t.w == nil || t.closed.Load() {
		return false, nil
	}
	if _, err := io.WriteString(t.w, head); err != nil {
		return true, err
	}
	sw := &stoppable{w: t.w, s: s, closed: &t.closed}
	err = write(sw)
	// ended closes the escape sequence the picture stopped in, so only
	// once some of the picture is out: before that there is none, and
	// iTerm's ending (BEL) would ring the bell.
	if errors.Is(err, errDrawStopped) && sw.passed {
		if _, werr := io.WriteString(t.w, ended); werr != nil {
			err = werr
		}
	}
	if _, werr := io.WriteString(t.w, tail); werr != nil && err == nil {
		err = werr
	}
	return true, err
}

// stoppable passes writes on until its stopper is stopped or the
// terminal closed. passed reports whether any of them reached the
// terminal.
type stoppable struct {
	w      io.Writer
	s      *stopper
	closed *atomic.Bool
	passed bool
}

func (w *stoppable) Write(p []byte) (int, error) {
	if w.s.stopped() || w.closed.Load() {
		return 0, errDrawStopped
	}
	n, err := w.w.Write(p)
	if n > 0 {
		w.passed = true
	}
	return n, err
}

// stopper tells work in progress that it is no longer wanted.
type stopper struct {
	once sync.Once
	ch   chan struct{}
}

func newStopper() *stopper { return &stopper{ch: make(chan struct{})} }

// stop says the work is no longer wanted. It may be called any number of
// times, from any goroutine.
func (s *stopper) stop() { s.once.Do(func() { close(s.ch) }) }

// stopped reports whether stop has been called.
func (s *stopper) stopped() bool {
	select {
	case <-s.ch:
		return true
	default:
		return false
	}
}

// done is closed when stop is called.
func (s *stopper) done() <-chan struct{} { return s.ch }
