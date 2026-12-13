package termimg

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"time"
)

// Terminal is what is known about the terminal pictures are drawn on: the
// best way to draw them, and what is needed to size them right.
type Terminal struct {
	// Protocol is the best way found to put pixels on this terminal;
	// Blocks when there is none.
	Protocol Protocol
	// Reason says, in a few words, why Protocol was chosen (for the log).
	Reason string
	// Replies are the terminal's answers to Query; zero when it wasn't
	// asked or said nothing.
	Replies Replies
	// FixedSixelCell is set for Windows Terminal, which lays Sixel
	// pictures out on a fixed grid of 10x20 pixels per cell, whatever the
	// font, and scales them to the font. A picture must be sized for that
	// grid: sized for the real font it would overflow the screen.
	FixedSixelCell bool
	// Multiplexer is set inside tmux, GNU screen or zellij, which stand
	// between the program and the real terminal: environment variables
	// then describe the terminal tmux was started from, not necessarily
	// the one in use, and Kitty and iTerm2 escapes are dropped unless the
	// user turned on passthrough.
	Multiplexer bool
	// ttyUntrusted is set by CheckTTY when the pixel size the kernel has
	// for the terminal can't be the terminal's own.
	ttyUntrusted bool
}

// Replies are a terminal's answers to the queries Query sends.
type Replies struct {
	// Answered is set once the terminal answered the device attributes
	// query, which every terminal does. Terminals answer in order, so the
	// other answers, if any, came before it; behind ConPTY that answer may
	// be the ConPTY's own, and the terminal's come later (see
	// QueryOptions.Grace).
	Answered bool
	// Sixel: the device attributes list 4, Sixel graphics.
	Sixel bool
	// Kitty: the terminal answered the Kitty graphics query with OK.
	Kitty bool
	// CellW, CellH are a cell's size in pixels, from CSI 16 t; 0 if the
	// terminal didn't say.
	CellW, CellH int
	// SixelColors is how many colour registers Sixel pictures may use,
	// from XTSMGRAPHICS; 0 if unknown.
	SixelColors int
	// SixelMaxW, SixelMaxH are the largest Sixel picture the terminal
	// takes, from XTSMGRAPHICS; 0 if unknown.
	SixelMaxW, SixelMaxH int
	// Version is the terminal's name and version as it gives them to
	// XTVERSION, such as "kitty(0.40.1)", "WezTerm 20240203-110809-5046fc22",
	// "iTerm2 3.5.10", "tmux 3.4", "xterm.js(6.1.0)" or "Konsole 25.04.0";
	// "" if it didn't say (Windows Terminal, Alacritty, Apple's Terminal).
	Version string
	// WinW, WinH are the text area's size in pixels, from CSI 14 t, and
	// Cols, Rows its size in cells, from CSI 18 t; 0 if not answered. Some
	// terminals give these but not the cell size (VTE, Alacritty), and in
	// VS Code they are more exact than its rounded cell size.
	WinW, WinH, Cols, Rows int
}

// QueryOptions are Query's settings.
type QueryOptions struct {
	// Timeout is how long to wait for each round of answers; 0 means a
	// second.
	Timeout time.Duration
	// NoKitty leaves the Kitty graphics query out. Through Windows'
	// ConPTY (local WSL, in Windows Terminal or VS Code) its answer is
	// lost and its last character arrives as an Alt+\ key press instead.
	// A multiplexer never answers it, and tmux shows it as the pane's
	// title.
	NoKitty bool
	// ConPTY says Windows' ConPTY may stand between the program and the
	// terminal (see ConPTY). Some ConPTYs answer the device attributes
	// query themselves and pass the other queries on, so the terminal's
	// answers can come after the one that should be last. XTVERSION,
	// whose answer would be typed into the app as text if it came after
	// Query is done, is then asked only when the device attributes answer
	// lists Sixel: a ConPTY's own never does.
	ConPTY bool
	// Grace is how long to go on reading after the device attributes
	// answer for the answers to the size queries, which a ConPTY passes on
	// to the terminal (see ask); 0 for none.
	Grace time.Duration
}

// QueryOptionsFor returns the options for asking the terminal of the
// environment getenv gives (pass os.Getenv), with timeout for each round.
// Behind ConPTY it waits a little for the terminal's late answers when a
// terminal is known to be there, Windows Terminal (WT_SESSION) or one
// named by TERM_PROGRAM: in the classic console window, where neither is
// set, nothing else is coming.
func QueryOptionsFor(getenv func(string) string, timeout time.Duration) QueryOptions {
	conpty := ConPTY(getenv)
	o := QueryOptions{
		Timeout: timeout,
		NoKitty: conpty || Multiplexer(getenv),
		ConPTY:  conpty,
	}
	if conpty && (getenv("WT_SESSION") != "" || getenv("TERM_PROGRAM") != "") {
		o.Grace = conPTYGrace
	}
	return o
}

func (o QueryOptions) timeout() time.Duration {
	if o.Timeout <= 0 {
		return time.Second
	}
	return o.Timeout
}

// CellSize returns the size in pixels of one cell to size pictures drawn
// with protocol p by, and whether that is known rather than guessed:
//
//   - Sixel in Windows Terminal: its fixed 10x20 (see FixedSixelCell);
//   - what the kernel says for tty (TTYCellSize), which follows font
//     changes and so is asked every time, and is in the pixels pictures
//     are drawn in (iTerm2's answer to CSI 16 t is in points);
//   - what the terminal answered at start to CSI 16 t (the cell) and to
//     CSI 14 t and 18 t (the text area, in pixels and in cells): the
//     smaller, where it gave both, as one can be rounded up (VS Code's
//     cell size is) and a picture a pixel too wide per cell would run off
//     the screen;
//   - otherwise a guess of 10x20, the cell of the VT340 that Sixel comes
//     from and a common size at 100% scaling.
//
// The iTerm protocol only goes by the kernel's sizes: iTerm2 answers in
// points, and behind ConPTY (WezTerm on Windows) the console may answer
// for the terminal. The answers still give it the cell's shape, though,
// as a guess 20 pixels high: WezTerm sizes a picture by its width alone,
// and only the right shape gets its height right.
//
// The kernel's sizes are passed over when CheckTTY found them wrong.
func (t Terminal) CellSize(p Protocol, tty *os.File) (w, h int, known bool) {
	if p == Sixel && t.FixedSixelCell {
		return 10, 20, true
	}
	if !t.ttyUntrusted {
		if w, h, ok := TTYCellSize(tty); ok {
			return w, h, true
		}
	}
	w, h, ok := t.answeredCell()
	switch {
	case !ok:
		return 10, 20, false
	case p == ITerm:
		return max(1, (20*w+h/2)/h), 20, false
	}
	return w, h, true
}

// CheckTTY compares the cell size the kernel has for tty (TTYCellSize)
// with the one the terminal answered at start, and makes CellSize go by
// the answers when the kernel's is more than an eighth narrower or
// shorter: then it isn't the terminal's own, such as one made up by an ssh
// client. A bigger one is believed: iTerm2 answers in points, half the
// pixels on a Retina screen, and some terminals count their padding in the
// kernel's size. Call it once, at start: later on the answers are out of
// date if the font changed, and the kernel's sizes follow it.
func (t *Terminal) CheckTTY(tty *os.File) {
	tw, th, ok1 := TTYCellSize(tty)
	aw, ah, ok2 := t.answeredCell()
	t.ttyUntrusted = ok1 && ok2 && (8*tw < 7*aw || 8*th < 7*ah)
}

// answeredCell is the cell size from the terminal's answers to CSI 16 t,
// 14 t and 18 t: the smaller where both give one.
func (t Terminal) answeredCell() (w, h int, ok bool) {
	r := t.Replies
	w1, h1, ok1 := cellFromWinsize(1, 1, r.CellW, r.CellH)
	w2, h2, ok2 := cellFromWinsize(r.Cols, r.Rows, r.WinW, r.WinH)
	switch {
	case ok1 && ok2:
		return min(w1, w2), min(h1, h2), true
	case ok1:
		return w1, h1, true
	case ok2:
		return w2, h2, true
	}
	return 0, 0, false
}

// SixelColors is how many colours to give a Sixel picture: what the
// terminal said it has, up to 256 (more gains nothing visible); 256 if it
// didn't say.
func (t Terminal) SixelColors() int {
	if n := t.Replies.SixelColors; n >= 2 {
		return min(n, 256)
	}
	return 256
}

// SixelMax is the largest Sixel picture the terminal said it takes, or 0,
// 0 for no known limit.
func (t Terminal) SixelMax() (w, h int) {
	if t.Replies.SixelMaxW > 0 && t.Replies.SixelMaxH > 0 {
		return t.Replies.SixelMaxW, t.Replies.SixelMaxH
	}
	return 0, 0
}

// The queries Query sends (see firstRound and secondRound for when).
const (
	// kittyQuery asks whether a 1x1 picture sent directly would be
	// accepted (a=q: check, don't store or show). id 31 marks the answer.
	kittyQuery = "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\"
	// versionQuery asks for the terminal's name and version (XTVERSION):
	// DCS > | text ST.
	versionQuery = "\x1b[>0q"
	// cellSizeQuery asks for a cell's size in pixels: CSI 6 ; h ; w t.
	cellSizeQuery = "\x1b[16t"
	// areaQuery asks for the text area's size in pixels and in cells:
	// CSI 4 ; h ; w t and CSI 8 ; rows ; cols t.
	areaQuery = "\x1b[14t\x1b[18t"
	// sixelQuery asks XTSMGRAPHICS for the number of colour registers
	// and the largest picture: CSI ? 1 ; 0 ; n S and CSI ? 2 ; 0 ; w ; h S.
	sixelQuery = "\x1b[?1;1;0S\x1b[?2;1;0S"
	// attributesQuery asks for the primary device attributes, CSI ? ... c.
	// Every terminal answers it, so it goes last and its answer says that
	// all the others have arrived.
	attributesQuery = "\x1b[c"
)

// answers says which of the answers that tell Query when to stop were in
// some input.
type answers struct {
	// attributes: the device attributes answer, which comes last.
	attributes bool
	// area: an answer to CSI 14 t, the text area's size in pixels, even
	// one without sizes in it.
	area bool
}

// parseReplies reads the terminal's answers in data into r, and reports
// which of the answers Query waits for were among them. Anything else in
// data is skipped: keys typed meanwhile, or answers to nothing we asked.
func parseReplies(data []byte, r *Replies) (seen answers) {
	for len(data) > 0 {
		i := bytes.IndexByte(data, 0x1b)
		if i < 0 || i+1 >= len(data) {
			return seen
		}
		data = data[i:]
		switch data[1] {
		case '[': // CSI: parameters, intermediates, a final byte
			j := 2
			for j < len(data) && data[j] >= 0x20 && data[j] <= 0x3f {
				j++
			}
			if j >= len(data) {
				return seen // incomplete
			}
			params, final := string(data[2:j]), data[j]
			data = data[j+1:]
			if parseCSIReply(params, final, r) {
				r.Answered, seen.attributes = true, true
			}
			if final == 't' && (params == "4" || strings.HasPrefix(params, "4;")) {
				seen.area = true
			}
		case '_': // APC, up to ESC \ (or BEL, which some terminals use)
			end, n := stringEnd(data[2:])
			if end < 0 {
				return seen
			}
			body := data[2 : 2+end]
			data = data[2+end+n:]
			if rest, ok := bytes.CutPrefix(body, []byte("G")); ok {
				keys, msg, _ := bytes.Cut(rest, []byte(";"))
				if hasKey(keys, "i=31") && bytes.HasPrefix(msg, []byte("OK")) {
					r.Kitty = true
				}
			}
		case 'P', ']': // DCS or OSC: only XTVERSION's answer is kept
			end, n := stringEnd(data[2:])
			if end < 0 {
				return seen
			}
			body := data[2 : 2+end]
			data = data[2+end+n:]
			if v, ok := bytes.CutPrefix(body, []byte(">|")); ok {
				r.Version = printable(v)
			}
		default:
			data = data[1:]
		}
	}
	return seen
}

// stringEnd finds the end of an escape string's body: the index of ESC \
// or BEL, and the length of that terminator; -1 if it hasn't arrived.
func stringEnd(b []byte) (end, n int) {
	for i, c := range b {
		switch {
		case c == 0x07:
			return i, 1
		case c == 0x1b && i+1 < len(b) && b[i+1] == '\\':
			return i, 2
		}
	}
	return -1, 0
}

// printable is b without control characters, at most 100 bytes of it.
func printable(b []byte) string {
	out := make([]byte, 0, min(len(b), 100))
	for _, c := range b {
		if c >= 0x20 && c != 0x7f && len(out) < 100 {
			out = append(out, c)
		}
	}
	return string(out)
}

// hasKey reports whether a comma-separated list of key=value contains kv.
func hasKey(list []byte, kv string) bool {
	for _, k := range bytes.Split(list, []byte(",")) {
		if string(k) == kv {
			return true
		}
	}
	return false
}

// parseCSIReply reads one CSI answer into r; true if it was the device
// attributes answer.
func parseCSIReply(params string, final byte, r *Replies) (attributes bool) {
	nums := func(s string) []int {
		var out []int
		for _, p := range bytes.Split([]byte(s), []byte(";")) {
			n, err := strconv.Atoi(string(p))
			if err != nil {
				n = -1
			}
			out = append(out, n)
		}
		return out
	}
	switch {
	case final == 'c' && len(params) > 0 && params[0] == '?':
		for _, n := range nums(params[1:]) {
			if n == 4 {
				r.Sixel = true
			}
		}
		return true
	case final == 't':
		p := nums(params)
		if len(p) != 3 || p[1] <= 0 || p[2] <= 0 {
			break
		}
		switch p[0] {
		case 6:
			r.CellH, r.CellW = p[1], p[2]
		case 4:
			r.WinH, r.WinW = p[1], p[2]
		case 8:
			r.Rows, r.Cols = p[1], p[2]
		}
	case final == 'S' && len(params) > 0 && params[0] == '?':
		p := nums(params[1:])
		switch {
		case len(p) == 3 && p[0] == 1 && p[1] == 0 && p[2] > 0:
			r.SixelColors = p[2]
		case len(p) == 4 && p[0] == 2 && p[1] == 0 && p[2] > 0 && p[3] > 0:
			r.SixelMaxW, r.SixelMaxH = p[2], p[3]
		}
	}
	return false
}
