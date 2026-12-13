package termimg

import (
	"strings"
	"testing"
)

func TestParseReplies(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want Replies
		done bool
	}{
		{
			"kitty: graphics, cell size, no sixel",
			"\x1b_Gi=31;OK\x1b\\\x1b[6;38;17t\x1b[?62;22;52c",
			Replies{Answered: true, Kitty: true, CellW: 17, CellH: 38}, true,
		},
		{
			"a Sixel terminal",
			"\x1b[6;20;10t\x1b[?61;4;6;7;14;21;22;23;24;28;32;42c",
			Replies{Answered: true, Sixel: true, CellW: 10, CellH: 20}, true,
		},
		{
			"XTSMGRAPHICS answers",
			"\x1b[?1;0;256S\x1b[?2;0;1000;1000S\x1b[?63;4c",
			Replies{Answered: true, Sixel: true, SixelColors: 256, SixelMaxW: 1000, SixelMaxH: 1000}, true,
		},
		{
			"XTSMGRAPHICS failures are ignored",
			"\x1b[?1;3;0S\x1b[?2;1S\x1b[?62c",
			Replies{Answered: true}, true,
		},
		{
			"only the device attributes: a plain terminal",
			"\x1b[?1;2c",
			Replies{Answered: true}, true,
		},
		{
			"Linux console",
			"\x1b[?6c",
			Replies{Answered: true}, true,
		},
		{
			"Kitty protocol error is not support",
			"\x1b_Gi=31;ENOENT:no such file\x1b\\\x1b[?62c",
			Replies{Answered: true}, true,
		},
		{
			"an OK for another image id is not ours",
			"\x1b_Gi=7;OK\x1b\\\x1b[?62c",
			Replies{Answered: true}, true,
		},
		{
			"BEL ends a string too",
			"\x1b_Gi=31;OK\a\x1b[?62c",
			Replies{Answered: true, Kitty: true}, true,
		},
		{
			"keys typed meanwhile are skipped; the name is kept",
			"hello\x1bP>|WezTerm 20240203-110809-5046fc22\x1b\\\x1b[6;20;10t\r\x1b[?62;4c",
			Replies{Answered: true, Sixel: true, CellW: 10, CellH: 20, Version: "WezTerm 20240203-110809-5046fc22"}, true,
		},
		{
			"a name ended by BEL, control characters dropped",
			"\x1bP>|kitty(0.40.1)\x7f\x01\a\x1b[?62c",
			Replies{Answered: true, Version: "kitty(0.40.1)"}, true,
		},
		{
			"other strings are skipped",
			"\x1bP1$r0m\x1b\\\x1b]11;rgb:0000/0000/0000\x1b\\\x1b[?62c",
			Replies{Answered: true}, true,
		},
		{
			"4 only counts in the device attributes",
			"\x1b[4;600;1200t\x1b[?62c",
			Replies{Answered: true, WinW: 1200, WinH: 600}, true,
		},
		{
			"the text area in pixels and in cells",
			"\x1b[4;600;1200t\x1b[8;30;120t",
			Replies{WinW: 1200, WinH: 600, Cols: 120, Rows: 30}, false,
		},
		{
			"not there yet",
			"\x1b_Gi=31;OK\x1b\\\x1b[6;20;1",
			Replies{Kitty: true}, false,
		},
		{
			"a string not finished yet",
			"\x1b_Gi=31;O",
			Replies{}, false,
		},
		{"nothing", "", Replies{}, false},
		{"a lone ESC", "\x1b", Replies{}, false},
		{"device attributes without ?: not an answer", "\x1b[62c", Replies{}, false},
		{"zero cell size ignored", "\x1b[6;0;0t\x1b[?62c", Replies{Answered: true}, true},
	}
	for _, tt := range tests {
		var got Replies
		done := parseReplies([]byte(tt.in), &got).attributes
		if got != tt.want || done != tt.done {
			t.Errorf("%s: got %+v done=%v, want %+v done=%v", tt.name, got, done, tt.want, tt.done)
		}
	}
}

// parseReplies says when an answer to CSI 14 t was there, sizes or not:
// behind ConPTY it is the last of the terminal's own answers.
func TestParseRepliesSeesTheArea(t *testing.T) {
	for in, want := range map[string]answers{
		"\x1b[4;600;1200t": {area: true},
		"\x1b[4;0;0t":      {area: true}, // no sizes, but answered
		"\x1b[4t":          {area: true},
		"\x1b[?1;0c":       {attributes: true},
		"\x1b[?1;0c\x1b[6;20;10t\x1b[4;600;1200t": {attributes: true, area: true},
		"\x1b[6;20;10t\x1b[8;30;120t":             {},
		"\x1b[48;600;1200t":                       {}, // not CSI 4 t
		"\x1b[4;600;12":                           {}, // not finished
	} {
		var r Replies
		if got := parseReplies([]byte(in), &r); got != want {
			t.Errorf("parseReplies(%q) saw %+v, want %+v", in, got, want)
		}
	}
}

// The answers may arrive in pieces: parsing what has come so far, again
// and again, reaches the same result.
func TestParseRepliesInPieces(t *testing.T) {
	all := "\x1b_Gi=31;OK\x1b\\\x1b[6;38;17t\x1b[?1;0;512S\x1b[?62;4;22c"
	for cut := 0; cut <= len(all); cut++ {
		var r Replies
		done := parseReplies([]byte(all[:cut]), &r).attributes
		if done != (cut == len(all)) {
			t.Fatalf("cut at %d: done=%v", cut, done)
		}
		if done {
			want := Replies{Answered: true, Sixel: true, Kitty: true, CellW: 17, CellH: 38, SixelColors: 512}
			if r != want {
				t.Fatalf("got %+v, want %+v", r, want)
			}
		}
	}
}

func TestTerminalSizes(t *testing.T) {
	wt := Terminal{Protocol: Sixel, FixedSixelCell: true, Replies: Replies{CellW: 19, CellH: 38}}
	if w, h, known := wt.CellSize(Sixel, nil); w != 10 || h != 20 || !known {
		t.Errorf("Windows Terminal Sixel cell = %d, %d, %v; want 10, 20, true", w, h, known)
	}
	// The fixed grid is for Sixel only.
	if w, h, known := wt.CellSize(Kitty, nil); w != 19 || h != 38 || !known {
		t.Errorf("Windows Terminal, other protocol = %d, %d, %v; want the answer 19, 38, true", w, h, known)
	}
	answered := Terminal{Replies: Replies{CellW: 9, CellH: 18}}
	if w, h, known := answered.CellSize(Sixel, nil); w != 9 || h != 18 || !known {
		t.Errorf("answered cell = %d, %d, %v", w, h, known)
	}
	nonsense := Terminal{Replies: Replies{CellW: 1, CellH: 1}}
	if w, h, known := nonsense.CellSize(Sixel, nil); w != 10 || h != 20 || known {
		t.Errorf("nonsense answer: cell = %d, %d, %v; want the 10x20 guess", w, h, known)
	}
	if w, h, known := (Terminal{}).CellSize(Kitty, nil); w != 10 || h != 20 || known {
		t.Errorf("nothing known: cell = %d, %d, %v", w, h, known)
	}
	// The text area divided by its cells (VTE, Alacritty: no CSI 16 t).
	area := Terminal{Replies: Replies{WinW: 1203, WinH: 612, Cols: 120, Rows: 30}}
	if w, h, known := area.CellSize(Kitty, nil); w != 10 || h != 20 || !known {
		t.Errorf("from the text area: cell = %d, %d, %v; want 10, 20, true", w, h, known)
	}
	// Both: the smaller, as VS Code rounds its cell size (7.7 to 8).
	both := Terminal{Replies: Replies{CellW: 8, CellH: 17, WinW: 924, WinH: 510, Cols: 120, Rows: 30}}
	if w, h, known := both.CellSize(Kitty, nil); w != 7 || h != 17 || !known {
		t.Errorf("cell and text area: cell = %d, %d, %v; want 7, 17, true", w, h, known)
	}
	// A text area without its cells isn't enough.
	if w, h, known := (Terminal{Replies: Replies{WinW: 1200, WinH: 600}}).CellSize(Kitty, nil); known {
		t.Errorf("text area alone: cell = %d, %d, known", w, h)
	}
	// iTerm2 answers in points: half the pixels on a Retina screen. The
	// shape is right, though: 7x17 is 8x20 in a cell 20 pixels high.
	if w, h, known := both.CellSize(ITerm, nil); w != 8 || h != 20 || known {
		t.Errorf("iTerm protocol from answers: cell = %d, %d, %v; want 8, 20, false", w, h, known)
	}
	if w, h, known := (Terminal{}).CellSize(ITerm, nil); w != 10 || h != 20 || known {
		t.Errorf("iTerm protocol without answers: cell = %d, %d, %v; want the guess", w, h, known)
	}

	if n := (Terminal{}).SixelColors(); n != 256 {
		t.Errorf("unknown colours: %d, want 256", n)
	}
	for in, want := range map[int]int{16: 16, 1024: 256, 1: 256, 2: 2} {
		if n := (Terminal{Replies: Replies{SixelColors: in}}).SixelColors(); n != want {
			t.Errorf("%d colour registers: %d, want %d", in, n, want)
		}
	}
	if w, h := (Terminal{Replies: Replies{SixelMaxW: 1000, SixelMaxH: 1000}}).SixelMax(); w != 1000 || h != 1000 {
		t.Errorf("SixelMax = %d, %d", w, h)
	}
	if w, h := (Terminal{Replies: Replies{SixelMaxW: 1000}}).SixelMax(); w != 0 || h != 0 {
		t.Errorf("half a SixelMax = %d, %d, want none", w, h)
	}
}

func TestQueryStrings(t *testing.T) {
	// Every query is one well-formed escape sequence.
	for _, q := range []string{kittyQuery, versionQuery, cellSizeQuery, areaQuery, sixelQuery, attributesQuery} {
		if !strings.HasPrefix(q, "\x1b") {
			t.Errorf("query %q doesn't start with ESC", q)
		}
	}
	if !strings.HasSuffix(kittyQuery, "\x1b\\") || !strings.Contains(kittyQuery, "i=31") || !strings.Contains(kittyQuery, "a=q") {
		t.Errorf("kittyQuery = %q", kittyQuery)
	}
	// The first round asks only what is answered with CSI sequences, the
	// device attributes last.
	if strings.Contains(firstRound, "\x1b_") || strings.Contains(firstRound, versionQuery) ||
		!strings.HasSuffix(firstRound, attributesQuery) || strings.Count(firstRound, attributesQuery) != 1 {
		t.Errorf("first round = %q", firstRound)
	}
	sixel := Replies{Answered: true, Sixel: true}
	plain := Replies{Answered: true}
	for _, tt := range []struct {
		name string
		opts QueryOptions
		r    Replies
		slow bool
		want string
	}{
		{"everything", QueryOptions{}, sixel, false, kittyQuery + versionQuery + sixelQuery + attributesQuery},
		{"no Sixel, no XTSMGRAPHICS", QueryOptions{}, plain, false, kittyQuery + versionQuery + attributesQuery},
		{"no Kitty", QueryOptions{NoKitty: true}, plain, false, versionQuery + attributesQuery},
		// Behind ConPTY a device attributes answer without Sixel may be
		// the ConPTY's own, ahead of the terminal's answers.
		{"ConPTY that may have answered itself", QueryOptions{NoKitty: true, ConPTY: true}, plain, false, ""},
		{"ConPTY that passed the terminal's answer on", QueryOptions{NoKitty: true, ConPTY: true}, sixel, false,
			versionQuery + sixelQuery + attributesQuery},
		// After a slow first round, only what is answered with CSI.
		{"slow, with Sixel", QueryOptions{}, sixel, true, sixelQuery + attributesQuery},
		{"slow, without Sixel", QueryOptions{}, plain, true, ""},
	} {
		if got := tt.opts.secondRound(tt.r, tt.slow); got != tt.want {
			t.Errorf("%s: second round = %q, want %q", tt.name, got, tt.want)
		}
	}
	if d := (QueryOptions{}).timeout(); d <= 0 {
		t.Errorf("default timeout %v", d)
	}
}
