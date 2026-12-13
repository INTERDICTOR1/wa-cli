package tui

import (
	"errors"
	"slices"
	"testing"

	"github.com/muesli/termenv"

	"github.com/codebyoketch/wa-cli/internal/termimg"
)

func envOf(env map[string]string) func(string) string {
	return func(k string) string { return env[k] }
}

func TestShouldQuery(t *testing.T) {
	real := goos
	t.Cleanup(func() { goos = real })

	goos = "linux"
	for _, tt := range []struct {
		env  map[string]string
		want bool
	}{
		{map[string]string{"TERM": "xterm-256color"}, true},
		{map[string]string{"TERM": "foot"}, true},
		{map[string]string{"TERM": ""}, false}, // not a terminal, or a very odd one
		{map[string]string{"TERM": "dumb"}, false},
		{map[string]string{"TERM": "linux"}, false},                       // the Linux console: no pictures anyway
		{map[string]string{"TERM": "screen", "STY": "1.pts-0.me"}, false}, // GNU screen
	} {
		if got := shouldQuery("auto", envOf(tt.env)); got != tt.want {
			t.Errorf("%v: shouldQuery = %v, want %v", tt.env, got, tt.want)
		}
	}
	// imageProtocol blocks needs nothing from the terminal: a way out for
	// a terminal that misbehaves when asked.
	for _, configured := range []string{"blocks", " Blocks "} {
		if shouldQuery(configured, envOf(map[string]string{"TERM": "xterm-256color"})) {
			t.Errorf("imageProtocol %q: asked all the same", configured)
		}
	}
	if !shouldQuery("sixel", envOf(map[string]string{"TERM": "xterm-256color"})) {
		t.Error("imageProtocol sixel: not asked, but the cell size is needed")
	}

	goos = "windows"
	if !shouldQuery("", envOf(nil)) {
		t.Error("a Windows console has no TERM, and is asked all the same")
	}
	if shouldQuery("", envOf(map[string]string{"TERM": "dumb"})) {
		t.Error("TERM=dumb on Windows is asked")
	}
}

// fakeTmux stands for askTmux: it gives client and err, and counts the
// times it was asked.
type fakeTmux struct {
	client tmuxClient
	err    error
	asked  int
}

func (f *fakeTmux) ask() (tmuxClient, error) {
	f.asked++
	return f.client, f.err
}

func TestChooseTerminal(t *testing.T) {
	tmuxEnv := envOf(map[string]string{"TMUX": "/tmp/tmux-0/default,1,0", "TERM": "tmux-256color"})
	sixel := termimg.Replies{Answered: true, Sixel: true}
	features := []string{"256", "RGB", "bpaste", "clipboard", "mouse", "sixel", "strikethrough", "sync", "title"}

	for _, tt := range []struct {
		name   string
		client tmuxClient
		err    error
		want   termimg.Protocol
	}{
		{"tmux in a Sixel terminal", tmuxClient{features: features, cellW: 10, cellH: 20}, nil, termimg.Sixel},
		{"tmux built with Sixel in a terminal without it",
			tmuxClient{features: slices.DeleteFunc(slices.Clone(features), func(f string) bool { return f == "sixel" }), cellW: 10, cellH: 20},
			nil, termimg.Blocks},
		// tmux passes Sixel on only when it knows its terminal's cell size
		// in pixels; inside WSL or VS Code it never does, and shows a box of
		// + instead.
		{"tmux that doesn't know its terminal's cell size", tmuxClient{features: features}, nil, termimg.Blocks},
		{"tmux that knows half of it", tmuxClient{features: features, cellW: 10}, nil, termimg.Blocks},
		{"tmux that can't be asked", tmuxClient{}, errors.New("exec: \"tmux\": executable file not found in $PATH"), termimg.Blocks},
	} {
		tmux := &fakeTmux{client: tt.client, err: tt.err}
		if got := chooseTerminal("auto", tmuxEnv, sixel, tmux.ask); got.Protocol != tt.want {
			t.Errorf("%s: %v (%s), want %v", tt.name, got.Protocol, got.Reason, tt.want)
		}
	}

	// The setting wins, and tmux isn't asked then.
	tmux := &fakeTmux{client: tmuxClient{features: features, cellW: 10, cellH: 20}}
	if got := chooseTerminal("sixel", tmuxEnv, termimg.Replies{Answered: true}, tmux.ask); got.Protocol != termimg.Sixel || got.Reason != "imageProtocol setting" {
		t.Errorf("imageProtocol sixel: %v (%s)", got.Protocol, got.Reason)
	}
	// Nor when there's no Sixel to check, or no tmux to ask.
	chooseTerminal("", tmuxEnv, termimg.Replies{Answered: true}, tmux.ask)
	if got := chooseTerminal("", envOf(map[string]string{"ZELLIJ": "0"}), sixel, tmux.ask); got.Protocol != termimg.Sixel {
		t.Errorf("zellij with Sixel: %v (%s)", got.Protocol, got.Reason)
	}
	// tmux on the far side of ssh: it says it has Sixel whatever its
	// terminal can show, and can't be asked.
	if got := chooseTerminal("", envOf(map[string]string{"TERM": "tmux-256color"}), sixel, tmux.ask); got.Protocol != termimg.Blocks {
		t.Errorf("tmux by TERM only: %v (%s), want blocks", got.Protocol, got.Reason)
	}
	if tmux.asked != 0 {
		t.Errorf("tmux asked %d times without need", tmux.asked)
	}

	if got := chooseTerminal(" Kitty ", envOf(nil), termimg.Replies{}, tmux.ask); got.Protocol != termimg.Kitty {
		t.Errorf("imageProtocol \" Kitty \": %v", got.Protocol)
	}
	if got := chooseTerminal("nonsense", envOf(map[string]string{"TERM": "xterm-kitty"}), termimg.Replies{}, tmux.ask); got.Protocol != termimg.Kitty {
		t.Errorf("an unknown setting means detect: %v", got.Protocol)
	}
}

func TestParseTmuxClient(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want tmuxClient
		ok   bool
	}{
		{"256,RGB,sixel,title|10|20\n", tmuxClient{features: []string{"256", "RGB", "sixel", "title"}, cellW: 10, cellH: 20}, true},
		{"256,RGB,sixel|0|0\n", tmuxClient{features: []string{"256", "RGB", "sixel"}}, true},
		// A tmux too old for a format prints nothing for it.
		{"256,RGB||\n", tmuxClient{features: []string{"256", "RGB"}}, true},
		{"||\n", tmuxClient{}, true},
		{"no server running\n", tmuxClient{}, false},
	} {
		got, err := parseTmuxClient(tt.in)
		if (err == nil) != tt.ok || !slices.Equal(got.features, tt.want.features) || got.cellW != tt.want.cellW || got.cellH != tt.want.cellH {
			t.Errorf("parseTmuxClient(%q) = %+v, %v; want %+v", tt.in, got, err, tt.want)
		}
	}
}

func TestColorsOf(t *testing.T) {
	noTmux := func() (tmuxClient, error) { return tmuxClient{}, errors.New("no tmux") }
	detect := func(env map[string]string, r termimg.Replies) termimg.Terminal {
		return termimg.DetectTerminal(envOf(env), r)
	}
	ssh := map[string]string{"TERM": "xterm-256color"} // what ssh leaves: no COLORTERM, no TERM_PROGRAM
	for _, tt := range []struct {
		name    string
		profile termenv.Profile
		env     map[string]string
		replies termimg.Replies
		tmux    func() (tmuxClient, error)
		want    termimg.Colors
	}{
		{"COLORTERM=truecolor", termenv.TrueColor, ssh, termimg.Replies{}, noTmux, termimg.TrueColor},
		{"nothing known", termenv.ANSI256, ssh, termimg.Replies{}, noTmux, termimg.Colors256},
		{"a plain terminal that answered", termenv.ANSI256, ssh, termimg.Replies{Answered: true}, noTmux, termimg.Colors256},
		// Through ssh the answers show a modern terminal.
		{"Windows Terminal through ssh", termenv.ANSI256, ssh, termimg.Replies{Answered: true, Sixel: true}, noTmux, termimg.TrueColor},
		{"kitty through ssh", termenv.ANSI256, ssh, termimg.Replies{Answered: true, Kitty: true}, noTmux, termimg.TrueColor},
		{"a terminal that gave its name", termenv.ANSI256, ssh, termimg.Replies{Answered: true, Version: "Konsole 25.04.0"}, noTmux, termimg.TrueColor},
		{"iTerm2 through ssh (LC_TERMINAL)", termenv.ANSI256, map[string]string{"TERM": "xterm-256color", "LC_TERMINAL": "iTerm2"},
			termimg.Replies{}, noTmux, termimg.TrueColor},
		{"VS Code", termenv.ANSI256, map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "vscode"}, termimg.Replies{}, noTmux, termimg.TrueColor},
		{"Windows Terminal running WSL", termenv.ANSI256, map[string]string{"TERM": "xterm-256color", "WT_SESSION": "x"}, termimg.Replies{}, noTmux, termimg.TrueColor},
		// Apple's Terminal before macOS 26 has 256 colours only.
		{"Apple's Terminal", termenv.ANSI256, map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "Apple_Terminal"},
			termimg.Replies{Answered: true}, noTmux, termimg.Colors256},
		{"the Linux console", termenv.ANSI, map[string]string{"TERM": "linux"}, termimg.Replies{}, noTmux, termimg.Colors256},
		// In tmux the answers are tmux's own: only tmux knows.
		{"tmux in a terminal with 24-bit colour", termenv.ANSI256, map[string]string{"TMUX": "x", "TERM": "tmux-256color"},
			termimg.Replies{Answered: true, Sixel: true, Version: "tmux 3.4"},
			func() (tmuxClient, error) { return tmuxClient{features: []string{"256", "RGB"}}, nil }, termimg.TrueColor},
		{"tmux in a terminal without", termenv.ANSI256, map[string]string{"TMUX": "x", "TERM": "tmux-256color", "WT_SESSION": "x"},
			termimg.Replies{Answered: true, Sixel: true, Version: "tmux 3.4"},
			func() (tmuxClient, error) { return tmuxClient{features: []string{"256"}}, nil }, termimg.Colors256},
		{"tmux through ssh", termenv.ANSI256, map[string]string{"TERM": "tmux-256color"},
			termimg.Replies{Answered: true, Sixel: true, Version: "tmux 3.4"}, noTmux, termimg.Colors256},
	} {
		got := colorsOf(tt.profile, detect(tt.env, tt.replies), envOf(tt.env), tt.tmux)
		if got != tt.want {
			t.Errorf("%s: colours %v, want %v", tt.name, got, tt.want)
		}
	}
}
