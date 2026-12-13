//go:build linux

package termimg

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// openPTY opens a pseudo terminal: the program's side (tty) and the side a
// terminal emulator would hold (pty).
func openPTY(t *testing.T) (pty, tty *os.File) {
	t.Helper()
	pty, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no pseudo terminals here: %v", err)
	}
	t.Cleanup(func() { pty.Close() })
	fd := int(pty.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Skipf("unlocking the pseudo terminal: %v", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Skipf("naming the pseudo terminal: %v", err)
	}
	tty, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("opening the pseudo terminal: %v", err)
	}
	t.Cleanup(func() { tty.Close() })
	return pty, tty
}

// The queries the fake terminal knows, one by one.
var knownQueries = []string{
	kittyQuery, versionQuery, cellSizeQuery, "\x1b[14t", "\x1b[18t",
	"\x1b[?1;1;0S", "\x1b[?2;1;0S", attributesQuery,
}

// fakeTerm is the terminal at the other end of a pseudo terminal. It
// answers each query it knows, in order, with answers[query] (nothing if
// that is ""). A query in later is answered after delay, behind those
// answered at once: a ConPTY answering some queries itself and passing the
// others on to the terminal. It records the queries it got.
type fakeTerm struct {
	mu    sync.Mutex
	asked []string
}

func startFakeTerm(pty *os.File, answers map[string]string, later map[string]bool, delay time.Duration) *fakeTerm {
	ft := &fakeTerm{}
	type deferred struct {
		at     time.Time
		answer string
	}
	queue := make(chan deferred, 64)
	go func() {
		for d := range queue {
			time.Sleep(time.Until(d.at))
			pty.WriteString(d.answer) //nolint:errcheck // the test may be over
		}
	}()
	go func() {
		defer close(queue)
		var pending []byte
		buf := make([]byte, 1024)
		for {
			n, err := pty.Read(buf)
			if err != nil {
				return
			}
			pending = append(pending, buf[:n]...)
			for len(pending) > 0 {
				q, partial := "", false
				for _, k := range knownQueries {
					if bytes.HasPrefix(pending, []byte(k)) {
						q = k
						break
					}
					partial = partial || bytes.HasPrefix([]byte(k), pending)
				}
				if q == "" {
					if partial {
						break // the rest of it is on its way
					}
					pending = pending[1:] // the line discipline's echo, say
					continue
				}
				pending = pending[len(q):]
				ft.mu.Lock()
				ft.asked = append(ft.asked, q)
				ft.mu.Unlock()
				switch a := answers[q]; {
				case a == "":
				case later[q]:
					queue <- deferred{time.Now().Add(delay), a}
				default:
					if _, err := pty.WriteString(a); err != nil {
						return
					}
				}
			}
		}
	}()
	return ft
}

func (ft *fakeTerm) queries() []string {
	ft.mu.Lock()
	defer ft.mu.Unlock()
	return slices.Clone(ft.asked)
}

// leftOver is what the program would read from tty after Query: answers
// that came too late, say. It waits for wait.
func leftOver(t *testing.T, tty *os.File, wait time.Duration) string {
	t.Helper()
	fd := int(tty.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		t.Fatal(err)
	}
	defer term.Restore(fd, state) //nolint:errcheck // a test
	var got []byte
	buf := make([]byte, 1024)
	for end := time.Now().Add(wait); time.Now().Before(end); {
		var fds unix.FdSet
		fds.Set(fd)
		tv := unix.NsecToTimeval(int64(20 * time.Millisecond))
		if n, _ := unix.Select(fd+1, &fds, nil, nil, &tv); n > 0 {
			if k, _ := unix.Read(fd, buf); k > 0 {
				got = append(got, buf[:k]...)
			}
		}
	}
	return string(got)
}

var (
	round1      = []string{cellSizeQuery, "\x1b[14t", "\x1b[18t", attributesQuery}
	kittyAnswer = "\x1b_Gi=31;OK\x1b\\"
)

// everyAnswer is a terminal that has it all.
var everyAnswer = map[string]string{
	kittyQuery:      kittyAnswer,
	versionQuery:    "\x1bP>|faketerm 1.0\x1b\\",
	cellSizeQuery:   "\x1b[6;40;18t",
	"\x1b[14t":      "\x1b[4;1200;1800t",
	"\x1b[18t":      "\x1b[8;30;100t",
	"\x1b[?1;1;0S":  "\x1b[?1;0;1024S",
	"\x1b[?2;1;0S":  "\x1b[?2;0;2000;1500S",
	attributesQuery: "\x1b[?62;4;22c",
}

func TestQueryAnsweringTerminal(t *testing.T) {
	pty, tty := openPTY(t)
	ft := startFakeTerm(pty, everyAnswer, nil, 0)
	r, err := Query(tty, tty, QueryOptions{Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	want := Replies{
		Answered: true, Sixel: true, Kitty: true, CellW: 18, CellH: 40, SixelColors: 1024, SixelMaxW: 2000, SixelMaxH: 1500,
		Version: "faketerm 1.0", WinW: 1800, WinH: 1200, Cols: 100, Rows: 30,
	}
	if r != want {
		t.Errorf("replies %+v, want %+v", r, want)
	}
	// The sizes first; the questions answered with strings only once those
	// are in, with XTSMGRAPHICS for a terminal that lists Sixel.
	wantAsked := append(slices.Clone(round1), kittyQuery, versionQuery, "\x1b[?1;1;0S", "\x1b[?2;1;0S", attributesQuery)
	if got := ft.queries(); !slices.Equal(got, wantAsked) {
		t.Errorf("asked %q, want %q", got, wantAsked)
	}
	if left := leftOver(t, tty, 100*time.Millisecond); left != "" {
		t.Errorf("left for the program: %q", left)
	}
}

// A terminal without Sixel isn't asked about Sixel.
func TestQueryPlainTerminal(t *testing.T) {
	pty, tty := openPTY(t)
	ft := startFakeTerm(pty, map[string]string{attributesQuery: "\x1b[?1;2c"}, nil, 0)
	r, err := Query(tty, tty, QueryOptions{Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	wantAsked := append(slices.Clone(round1), kittyQuery, versionQuery, attributesQuery)
	if got := ft.queries(); r != (Replies{Answered: true}) || !slices.Equal(got, wantAsked) {
		t.Errorf("replies %+v after asking %q", r, got)
	}
}

// NoKitty leaves the Kitty query out.
func TestQueryWithoutKitty(t *testing.T) {
	pty, tty := openPTY(t)
	ft := startFakeTerm(pty, everyAnswer, nil, 0)
	r, err := Query(tty, tty, QueryOptions{Timeout: 3 * time.Second, NoKitty: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := ft.queries(); slices.Contains(got, kittyQuery) || r.Kitty || r.Version != "faketerm 1.0" {
		t.Errorf("asked %q, replies %+v", got, r)
	}
}

func TestQuerySilentTerminal(t *testing.T) {
	pty, tty := openPTY(t)
	go func() { // drain the queries, answer nothing
		buf := make([]byte, 1024)
		for {
			if _, err := pty.Read(buf); err != nil {
				return
			}
		}
	}()
	before, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	r, err := Query(tty, tty, QueryOptions{Timeout: 300 * time.Millisecond})
	if !errors.Is(err, errNoAnswer) || r != (Replies{}) {
		t.Errorf("Query = %+v, %v; want nothing and errNoAnswer", r, err)
	}
	if d := time.Since(start); d < 250*time.Millisecond || d > 2*time.Second {
		t.Errorf("gave up after %v, want about 300ms", d)
	}
	after, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	if *before != *after {
		t.Error("the terminal was left in raw mode")
	}
}

// A terminal that answers after Query has given up (a slow link) is never
// asked the questions whose late answers would be typed into the program as
// text: what reaches the program then is CSI sequences, which Bubble Tea
// ignores.
func TestQueryAnswersTooLate(t *testing.T) {
	pty, tty := openPTY(t)
	late := map[string]bool{}
	for q := range everyAnswer {
		late[q] = true
	}
	ft := startFakeTerm(pty, everyAnswer, late, 400*time.Millisecond)
	if _, err := Query(tty, tty, QueryOptions{Timeout: 300 * time.Millisecond}); !errors.Is(err, errNoAnswer) {
		t.Fatalf("Query: %v, want errNoAnswer", err)
	}
	if got := ft.queries(); !slices.Equal(got, round1) {
		t.Errorf("asked %q, want only %q", got, round1)
	}
	if left := leftOver(t, tty, 300*time.Millisecond); strings.Contains(left, "\x1bP") || strings.Contains(left, "\x1b_") {
		t.Errorf("an escape string reached the program: %q", left)
	}
}

// A terminal that took more than half the timeout to answer the first round
// is then asked only XTSMGRAPHICS, whose answer is a CSI sequence: over a
// link that slow, the Kitty and XTVERSION answers might come after Query
// is done, and be typed into the program.
func TestQuerySlowLink(t *testing.T) {
	pty, tty := openPTY(t)
	late := map[string]bool{}
	for q := range everyAnswer {
		late[q] = true
	}
	ft := startFakeTerm(pty, everyAnswer, late, 600*time.Millisecond)
	r, err := Query(tty, tty, QueryOptions{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	wantAsked := append(slices.Clone(round1), "\x1b[?1;1;0S", "\x1b[?2;1;0S", attributesQuery)
	if got := ft.queries(); !slices.Equal(got, wantAsked) {
		t.Errorf("asked %q, want %q", got, wantAsked)
	}
	if !r.Sixel || r.CellW != 18 || r.SixelMaxW != 2000 || r.Kitty || r.Version != "" {
		t.Errorf("replies %+v", r)
	}
}

// conptyAnswers is Windows' own ConPTY in front of a terminal: it answers
// the device attributes (without Sixel) and CSI 18 t itself, and passes the
// rest on to the terminal, whose answers come later (later).
var conptyAnswers = map[string]string{
	versionQuery:    "\x1bP>|WezTerm 20240203-110809-5046fc22\x1b\\",
	cellSizeQuery:   "\x1b[6;20;10t",
	"\x1b[14t":      "\x1b[4;600;1200t",
	"\x1b[18t":      "\x1b[8;30;120t",
	attributesQuery: "\x1b[?1;0c",
}

var conptyPasses = map[string]bool{versionQuery: true, cellSizeQuery: true, "\x1b[14t": true}

// Behind such a ConPTY, Query waits a little for the terminal's answers to
// the size queries, which come after the device attributes answer, and
// stops once the last of them is in. It never asks XTVERSION there.
func TestQueryBehindConPTY(t *testing.T) {
	pty, tty := openPTY(t)
	ft := startFakeTerm(pty, conptyAnswers, conptyPasses, 30*time.Millisecond)
	start := time.Now()
	r, err := Query(tty, tty, QueryOptions{Timeout: 3 * time.Second, NoKitty: true, ConPTY: true, Grace: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v: the wait didn't stop at the terminal's last answer", d)
	}
	want := Replies{Answered: true, CellW: 10, CellH: 20, WinW: 1200, WinH: 600, Cols: 120, Rows: 30}
	if r != want {
		t.Errorf("replies %+v, want %+v", r, want)
	}
	if got := ft.queries(); !slices.Equal(got, round1) {
		t.Errorf("asked %q, want only %q", got, round1)
	}
	if left := leftOver(t, tty, 150*time.Millisecond); left != "" {
		t.Errorf("left for the program: %q", left)
	}
}

// Without the grace period the terminal's late answers are lost, but they
// are CSI sequences only.
func TestQueryBehindConPTYWithoutGrace(t *testing.T) {
	pty, tty := openPTY(t)
	ft := startFakeTerm(pty, conptyAnswers, conptyPasses, 30*time.Millisecond)
	r, err := Query(tty, tty, QueryOptions{Timeout: 3 * time.Second, NoKitty: true, ConPTY: true})
	if err != nil {
		t.Fatal(err)
	}
	if r != (Replies{Answered: true, Cols: 120, Rows: 30}) {
		t.Errorf("replies %+v", r)
	}
	if got := ft.queries(); slices.Contains(got, versionQuery) {
		t.Errorf("asked %q", got)
	}
	if left := leftOver(t, tty, 150*time.Millisecond); strings.Contains(left, "\x1bP") || strings.Contains(left, "\x1b_") {
		t.Errorf("an escape string reached the program: %q", left)
	}
}

// A terminal behind ConPTY that doesn't answer CSI 14 t (the classic
// console window, Windows Terminal before 1.22) costs the grace period, no
// more.
func TestQueryBehindConPTYGraceEnds(t *testing.T) {
	pty, tty := openPTY(t)
	startFakeTerm(pty, map[string]string{"\x1b[18t": "\x1b[8;30;120t", attributesQuery: "\x1b[?1;0c"}, nil, 0)
	start := time.Now()
	r, err := Query(tty, tty, QueryOptions{Timeout: 3 * time.Second, NoKitty: true, ConPTY: true, Grace: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 150*time.Millisecond || d > 2*time.Second {
		t.Errorf("took %v, want about the 200ms grace period", d)
	}
	if r != (Replies{Answered: true, Cols: 120, Rows: 30}) {
		t.Errorf("replies %+v", r)
	}
}

// A ConPTY that passes the device attributes query on to the terminal
// (Windows Terminal 1.22 and later) gets the terminal's answer, which lists
// Sixel: everything is in order then, and XTVERSION is asked.
func TestQueryBehindConPTYThatPassesAllOn(t *testing.T) {
	pty, tty := openPTY(t)
	ft := startFakeTerm(pty, everyAnswer, nil, 0)
	r, err := Query(tty, tty, QueryOptions{Timeout: 3 * time.Second, NoKitty: true, ConPTY: true, Grace: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	wantAsked := append(slices.Clone(round1), versionQuery, "\x1b[?1;1;0S", "\x1b[?2;1;0S", attributesQuery)
	if got := ft.queries(); !slices.Equal(got, wantAsked) || r.Version != "faketerm 1.0" || r.SixelColors != 1024 {
		t.Errorf("asked %q, replies %+v", got, r)
	}
}

// discardInput throws away what has arrived and not been read.
func TestDiscardInput(t *testing.T) {
	pty, tty := openPTY(t)
	fd := int(tty.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		t.Fatal(err)
	}
	defer term.Restore(fd, state) //nolint:errcheck // a test
	if _, err := pty.WriteString("\x1bP>|late\x1b\\typed"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	discardInput(fd)
	var fds unix.FdSet
	fds.Set(fd)
	tv := unix.NsecToTimeval(int64(50 * time.Millisecond))
	if n, _ := unix.Select(fd+1, &fds, nil, nil, &tv); n > 0 {
		t.Error("input left after discardInput")
	}
}

func TestQueryNotATerminal(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "plain")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := Query(f, f, QueryOptions{}); !errors.Is(err, errNotTerminal) {
		t.Errorf("Query on a file: %v", err)
	}
	if _, err := Query(nil, nil, QueryOptions{}); !errors.Is(err, errNotTerminal) {
		t.Errorf("Query on nil: %v", err)
	}
}

func setWinsize(t *testing.T, tty *os.File, cols, rows, xpix, ypix uint16) {
	t.Helper()
	ws := &unix.Winsize{Row: rows, Col: cols, Xpixel: xpix, Ypixel: ypix}
	if err := unix.IoctlSetWinsize(int(tty.Fd()), unix.TIOCSWINSZ, ws); err != nil {
		t.Fatal(err)
	}
}

func TestTTYCellSizeFromKernel(t *testing.T) {
	_, tty := openPTY(t)
	setWinsize(t, tty, 120, 30, 1200, 600)
	if w, h, ok := TTYCellSize(tty); w != 10 || h != 20 || !ok {
		t.Errorf("TTYCellSize = %d, %d, %v; want 10, 20, true", w, h, ok)
	}
	// A terminal that leaves the pixels out.
	setWinsize(t, tty, 120, 30, 0, 0)
	if _, _, ok := TTYCellSize(tty); ok {
		t.Error("TTYCellSize reported a size the terminal didn't give")
	}
	// Windows' ssh client says 640x480 whatever the window.
	for _, size := range [][2]uint16{{80, 24}, {120, 30}, {160, 45}} {
		setWinsize(t, tty, size[0], size[1], 640, 480)
		if w, h, ok := TTYCellSize(tty); ok {
			t.Errorf("%dx%d cells in 640x480 pixels: TTYCellSize = %d, %d, true; want none", size[0], size[1], w, h)
		}
	}
}

// CheckTTY passes over a kernel cell size much smaller than the one the
// terminal answered, and only then; one it believes is followed later on,
// as the font changes.
func TestCheckTTY(t *testing.T) {
	_, tty := openPTY(t)
	answered := Replies{Answered: true, Sixel: true, CellW: 10, CellH: 20}
	for _, tt := range []struct {
		name               string
		xpix, ypix         uint16
		replies            Replies
		wantW, wantH       int
		wantKnown, trusted bool
	}{
		{"agrees", 1200, 600, answered, 10, 20, true, true},
		{"a size made up by an ssh client", 600, 480, answered, 10, 20, true, false},
		{"a pixel narrower: rounding, padding", 1080, 600, answered, 9, 20, true, true},
		{"iTerm2 answers in points: the kernel's pixels are twice that", 2400, 1200, answered, 20, 40, true, true},
		{"no answers to compare with", 600, 480, Replies{Answered: true}, 5, 16, true, true},
	} {
		setWinsize(t, tty, 120, 30, tt.xpix, tt.ypix)
		tm := Terminal{Protocol: Sixel, Replies: tt.replies}
		tm.CheckTTY(tty)
		if tm.ttyUntrusted == tt.trusted {
			t.Errorf("%s: trusted = %v, want %v", tt.name, !tm.ttyUntrusted, tt.trusted)
		}
		if w, h, known := tm.CellSize(Sixel, tty); w != tt.wantW || h != tt.wantH || known != tt.wantKnown {
			t.Errorf("%s: CellSize = %d, %d, %v; want %d, %d, %v", tt.name, w, h, known, tt.wantW, tt.wantH, tt.wantKnown)
		}
	}

	// Trusted at start, the kernel's size is followed as the font grows.
	setWinsize(t, tty, 120, 30, 1200, 600)
	trusted := Terminal{Protocol: Sixel, Replies: answered}
	trusted.CheckTTY(tty)
	setWinsize(t, tty, 120, 30, 1440, 720)
	if w, h, _ := trusted.CellSize(Sixel, tty); w != 12 || h != 24 {
		t.Errorf("after the font grew: CellSize = %d, %d; want 12, 24", w, h)
	}
}
