package termimg

import (
	"testing"
	"time"
)

// onUnix makes the package see a Unix system for the rest of the test: the
// expectations that aren't about Windows are Unix ones, and on Windows
// everything is behind ConPTY.
func onUnix(t *testing.T) {
	real := goos
	goos = "linux"
	t.Cleanup(func() { goos = real })
}

func TestDetect(t *testing.T) {
	onUnix(t)
	tests := []struct {
		name string
		env  map[string]string
		want Protocol
	}{
		{"nothing set", nil, Blocks},
		{"plain xterm", map[string]string{"TERM": "xterm-256color"}, Blocks},
		{"Windows Terminal", map[string]string{"WT_SESSION": "c0ffee00-1234-5678-9abc-def012345678"}, Sixel},
		{"Windows Terminal running WSL", map[string]string{"WT_SESSION": "x", "TERM": "xterm-256color"}, Sixel},
		{"old Windows console", map[string]string{"TERM": ""}, Blocks},
		{"iTerm2", map[string]string{"TERM_PROGRAM": "iTerm.app", "TERM": "xterm-256color"}, ITerm},
		{"iTerm2 through ssh", map[string]string{"LC_TERMINAL": "iTerm2", "TERM": "xterm-256color"}, ITerm},
		{"WezTerm", map[string]string{"TERM_PROGRAM": "WezTerm", "TERM": "xterm-256color"}, Kitty},
		{"Kitty by window id", map[string]string{"KITTY_WINDOW_ID": "1", "TERM": "xterm-256color"}, Kitty},
		{"Kitty by TERM", map[string]string{"TERM": "xterm-kitty"}, Kitty},
		{"Ghostty", map[string]string{"TERM_PROGRAM": "ghostty", "TERM": "xterm-ghostty"}, Kitty},
		{"xterm built with Sixel", map[string]string{"TERM": "xterm-sixel"}, Sixel},
		{"a TERM that mentions sixel", map[string]string{"TERM": "yaft-256color-sixel"}, Sixel},
		{"mlterm by TERM_PROGRAM", map[string]string{"TERM_PROGRAM": "mlterm"}, Sixel},
		{"mlterm by TERM", map[string]string{"TERM": "mlterm-256color"}, Sixel},
		{"foot", map[string]string{"TERM": "foot"}, Sixel},
		{"foot-extra", map[string]string{"TERM": "foot-extra"}, Sixel},
		{"foot by TERM_PROGRAM", map[string]string{"TERM_PROGRAM": "foot"}, Sixel},
		{"Apple Terminal", map[string]string{"TERM_PROGRAM": "Apple_Terminal", "TERM": "xterm-256color"}, Blocks},
		{"VS Code", map[string]string{"TERM_PROGRAM": "vscode", "TERM": "xterm-256color"}, Blocks},
		{"tmux", map[string]string{"TERM": "tmux-256color", "TMUX": "/tmp/tmux-1000/default,1,0"}, Blocks},
		// The order of the checks, when several match.
		{"a terminal started from Windows Terminal", map[string]string{"WT_SESSION": "x", "TERM_PROGRAM": "WezTerm"}, Kitty},
		{"VS Code started from Windows Terminal", map[string]string{"WT_SESSION": "x", "TERM_PROGRAM": "vscode"}, Blocks},
		{"kitty started from WSL in Windows Terminal", map[string]string{"WT_SESSION": "x", "TERM": "xterm-kitty"}, Kitty},
		{"iTerm wins over Kitty", map[string]string{"LC_TERMINAL": "iTerm2", "KITTY_WINDOW_ID": "1"}, ITerm},
		{"Kitty wins over a sixel TERM", map[string]string{"KITTY_WINDOW_ID": "1", "TERM": "xterm-sixel"}, Kitty},
		// Exact names only.
		{"case matters", map[string]string{"TERM_PROGRAM": "wezterm"}, Blocks},
		{"kitty must be the whole TERM", map[string]string{"TERM": "xterm-kitty-like"}, Blocks},
	}
	for _, tt := range tests {
		got := Detect(func(key string) string { return tt.env[key] })
		if got != tt.want {
			t.Errorf("%s: Detect = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestProtocolNames(t *testing.T) {
	names := map[Protocol]string{Blocks: "blocks", Sixel: "sixel", ITerm: "iterm", Kitty: "kitty"}
	for p, name := range names {
		if got := p.String(); got != name {
			t.Errorf("Protocol(%d).String() = %q, want %q", int(p), got, name)
		}
		if got, ok := ParseProtocol(name); !ok || got != p {
			t.Errorf("ParseProtocol(%q) = %v, %v; want %v, true", name, got, ok, p)
		}
	}
	for in, want := range map[string]Protocol{"SIXEL": Sixel, " Kitty\n": Kitty, "iTerm": ITerm, "Blocks": Blocks} { //nolint:gocritic // the stray whitespace is what this tests
		if got, ok := ParseProtocol(in); !ok || got != want {
			t.Errorf("ParseProtocol(%q) = %v, %v; want %v, true", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "auto", "Auto", "none", "sixels", "iterm2", "half-blocks", "0", "kitty graphics"} {
		if got, ok := ParseProtocol(in); ok || got != Blocks {
			t.Errorf("ParseProtocol(%q) = %v, %v; want blocks, false", in, got, ok)
		}
	}
	// A number that isn't a protocol still prints as something sensible.
	for _, p := range []Protocol{-1, 4, 99} {
		if got := p.String(); got != "blocks" {
			t.Errorf("Protocol(%d).String() = %q, want blocks", int(p), got)
		}
	}
	// The zero value is the fallback that works everywhere.
	var zero Protocol
	if zero != Blocks {
		t.Error("the zero Protocol is not Blocks")
	}
}

func TestDetectTerminal(t *testing.T) {
	tests := []struct {
		name      string
		env       map[string]string
		replies   Replies
		want      Protocol
		fixedCell bool
		mux       bool
	}{
		{name: "Windows Terminal sizes Sixel by its own grid",
			env: map[string]string{"WT_SESSION": "x"}, want: Sixel, fixedCell: true},
		{name: "a plain terminal that answered nothing",
			env: map[string]string{"TERM": "xterm-256color"}, want: Blocks},
		{name: "an unknown terminal that accepted the Kitty query",
			env: map[string]string{"TERM": "xterm-256color"}, replies: Replies{Answered: true, Kitty: true}, want: Kitty},
		{name: "an unknown terminal that lists Sixel",
			env: map[string]string{"TERM": "xterm-256color"}, replies: Replies{Answered: true, Sixel: true}, want: Sixel},
		{name: "Kitty preferred over Sixel when both are answered",
			env: map[string]string{"TERM": "xterm-256color"}, replies: Replies{Answered: true, Kitty: true, Sixel: true}, want: Kitty},
		{name: "VS Code with images turned on",
			env: map[string]string{"TERM_PROGRAM": "vscode"}, replies: Replies{Answered: true, Sixel: true}, want: Sixel},
		{name: "iTerm2's own protocol even where it answers the Kitty query",
			env: map[string]string{"TERM_PROGRAM": "iTerm.app"}, replies: Replies{Answered: true, Kitty: true, Sixel: true}, want: ITerm},
		{name: "iTerm2 through ssh, by its name only",
			env:     map[string]string{"TERM": "xterm-256color"},
			replies: Replies{Answered: true, Sixel: true, Version: "iTerm2 3.5.10"}, want: ITerm},
		{name: "Windows Terminal 1.22 and later, asked",
			env:     map[string]string{"WT_SESSION": "x"},
			replies: Replies{Answered: true, Sixel: true, CellW: 10, CellH: 20}, want: Sixel, fixedCell: true},
		{name: "Windows Terminal before 1.22 answers without Sixel",
			env: map[string]string{"WT_SESSION": "x"}, replies: Replies{Answered: true}, want: Blocks},
		{name: "Windows Terminal without WT_SESSION (opened by double-click)",
			env: nil, replies: Replies{Answered: true, Sixel: true, CellW: 10, CellH: 20}, want: Sixel},
		{name: "the classic console window",
			env: map[string]string{}, replies: Replies{Answered: true}, want: Blocks},
		{name: "kitty by its name, the query not sent",
			env: map[string]string{"TERM": "xterm-256color"}, replies: Replies{Answered: true, Version: "kitty(0.40.1)"}, want: Kitty},
		{name: "foot that answered without Sixel is believed",
			env: map[string]string{"TERM": "foot"}, replies: Replies{Answered: true}, want: Blocks},
		// tmux that can't be asked about its terminal: what it says about
		// Sixel is about itself.
		{name: "tmux through ssh, by its name only",
			env:     map[string]string{"TERM": "xterm-256color"},
			replies: Replies{Answered: true, Sixel: true, Version: "tmux 3.4"}, want: Blocks, mux: true},
		{name: "tmux through ssh, by TERM only",
			env:     map[string]string{"TERM": "tmux-256color"},
			replies: Replies{Answered: true, Sixel: true}, want: Blocks, mux: true},
		{name: "tmux that passes Sixel on",
			env:     map[string]string{"TERM": "tmux-256color", "TMUX": "/tmp/tmux-1000/default,1,0", "TERM_PROGRAM": "tmux"},
			replies: Replies{Answered: true, Sixel: true}, want: Sixel, mux: true},
		{name: "tmux drops Kitty pictures",
			env:     map[string]string{"TERM": "tmux-256color", "TMUX": "x", "KITTY_WINDOW_ID": "1"},
			replies: Replies{Answered: true, Kitty: true}, want: Blocks, mux: true},
		{name: "tmux inside Windows Terminal",
			env:     map[string]string{"TERM": "tmux-256color", "TMUX": "x", "TERM_PROGRAM": "tmux", "WT_SESSION": "x"},
			replies: Replies{Answered: true, Sixel: true}, want: Sixel, fixedCell: true, mux: true},
		{name: "GNU screen by TERM", env: map[string]string{"TERM": "screen.xterm-256color"}, want: Blocks, mux: true},
		{name: "GNU screen by STY", env: map[string]string{"STY": "1234.pts-0.host", "TERM": "xterm-256color"}, want: Blocks, mux: true},
		{name: "zellij", env: map[string]string{"ZELLIJ": "0", "TERM": "xterm-256color"}, replies: Replies{Answered: true, Sixel: true}, want: Sixel, mux: true},
	}
	onUnix(t)
	for _, tt := range tests {
		got := DetectTerminal(func(key string) string { return tt.env[key] }, tt.replies)
		if got.Protocol != tt.want || got.FixedSixelCell != tt.fixedCell || got.Multiplexer != tt.mux {
			t.Errorf("%s: got %v (fixed cell %v, multiplexer %v), want %v (%v, %v)",
				tt.name, got.Protocol, got.FixedSixelCell, got.Multiplexer, tt.want, tt.fixedCell, tt.mux)
		}
		if got.Reason == "" {
			t.Errorf("%s: no reason given", tt.name)
		}
		if got.Replies != tt.replies {
			t.Errorf("%s: the replies were not kept", tt.name)
		}
	}
}

func TestDetectTerminalOnWindows(t *testing.T) {
	real := goos
	goos = "windows"
	t.Cleanup(func() { goos = real })
	tests := []struct {
		name    string
		env     map[string]string
		replies Replies
		want    Protocol
	}{
		{"WezTerm's ConPTY drops Kitty and Sixel", map[string]string{"TERM_PROGRAM": "WezTerm"}, Replies{Answered: true}, ITerm},
		{"WezTerm started from Windows Terminal", map[string]string{"WT_SESSION": "x", "TERM_PROGRAM": "WezTerm"}, Replies{}, ITerm},
		{"VS Code 1.110 with images on", map[string]string{"TERM_PROGRAM": "vscode", "TERM_PROGRAM_VERSION": "1.110.2"},
			Replies{Answered: true, Sixel: true}, Kitty},
		{"VS Code before 1.110 with images on", map[string]string{"TERM_PROGRAM": "vscode", "TERM_PROGRAM_VERSION": "1.104.0"},
			Replies{Answered: true, Sixel: true}, Sixel},
		{"VS Code with images off", map[string]string{"TERM_PROGRAM": "vscode", "TERM_PROGRAM_VERSION": "1.120.0"},
			Replies{Answered: true}, Blocks},
		{"Windows Terminal, not asked", map[string]string{"WT_SESSION": "x"}, Replies{}, Sixel},
	}
	for _, tt := range tests {
		got := DetectTerminal(func(key string) string { return tt.env[key] }, tt.replies)
		if got.Protocol != tt.want {
			t.Errorf("%s: got %v (%s), want %v", tt.name, got.Protocol, got.Reason, tt.want)
		}
	}
}

func TestVSCodeHasKitty(t *testing.T) {
	for v, want := range map[string]bool{
		"1.110.0": true, "1.110.2": true, "1.112.0-insider": true, "1.125": true, "2.0.0": true,
		"1.109.9": false, "1.99.0": false, "": false, "x.y": false, "1": false, "1.110x": true,
	} {
		if got := vscodeHasKitty(v); got != want {
			t.Errorf("vscodeHasKitty(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestConPTY(t *testing.T) {
	wsl := map[string]string{"WSL_DISTRO_NAME": "Ubuntu", "WSL_INTEROP": "/run/WSL/1_interop"}
	with := func(extra map[string]string) map[string]string {
		env := map[string]string{}
		for k, v := range wsl {
			env[k] = v
		}
		for k, v := range extra {
			env[k] = v
		}
		return env
	}
	tests := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"Linux", map[string]string{"TERM": "xterm-256color"}, false},
		{"WSL in Windows Terminal", with(map[string]string{"WT_SESSION": "x"}), true},
		{"WSL in a local VS Code window", with(nil), true},
		{"WSL in WezTerm on Windows", with(map[string]string{"TERM_PROGRAM": "WezTerm"}), true},
		{"WezTerm under WSLg", with(map[string]string{"TERM_PROGRAM": "WezTerm", "WEZTERM_PANE": "0"}), false},
		{"kitty under WSLg", with(map[string]string{"TERM": "xterm-kitty", "KITTY_WINDOW_ID": "1"}), false},
		{"Ghostty under WSLg", with(map[string]string{"TERM": "xterm-ghostty"}), false},
		{"VS Code Remote-WSL", with(map[string]string{"TERM_PROGRAM": "vscode"}), false},
		{"WSL 1 has no WSL_INTEROP but the name", map[string]string{"WSL_DISTRO_NAME": "Debian"}, true},
	}
	real := goos
	t.Cleanup(func() { goos = real })
	goos = "linux"
	for _, tt := range tests {
		if got := ConPTY(func(k string) string { return tt.env[k] }); got != tt.want {
			t.Errorf("%s: ConPTY = %v, want %v", tt.name, got, tt.want)
		}
	}

	goos = "windows"
	if !ConPTY(func(string) string { return "" }) {
		t.Error("a Windows program is always behind ConPTY")
	}
}

func TestMultiplexer(t *testing.T) {
	for _, tt := range []struct {
		env  map[string]string
		want bool
	}{
		{map[string]string{"TERM": "xterm-256color"}, false},
		{map[string]string{"TMUX": "/tmp/tmux-1000/default,1,0", "TERM": "tmux-256color"}, true},
		{map[string]string{"TERM": "tmux-256color"}, true},   // through ssh
		{map[string]string{"TERM": "screen-256color"}, true}, // screen, or tmux before 2.1
		{map[string]string{"STY": "1234.pts-0.host", "TERM": "xterm"}, true},
		{map[string]string{"ZELLIJ": "0", "TERM": "xterm-256color"}, true},
		{map[string]string{"TERM_PROGRAM": "tmux"}, false}, // left behind by a tmux the program isn't in
	} {
		if got := Multiplexer(func(k string) string { return tt.env[k] }); got != tt.want {
			t.Errorf("%v: Multiplexer = %v, want %v", tt.env, got, tt.want)
		}
	}
}

func TestQueryOptionsFor(t *testing.T) {
	real := goos
	t.Cleanup(func() { goos = real })
	wsl := func(extra map[string]string) map[string]string {
		env := map[string]string{"WSL_DISTRO_NAME": "Ubuntu", "TERM": "xterm-256color"}
		for k, v := range extra {
			env[k] = v
		}
		return env
	}
	for _, tt := range []struct {
		name string
		goos string
		env  map[string]string
		want QueryOptions
	}{
		{"a Linux terminal", "linux", map[string]string{"TERM": "xterm-256color"}, QueryOptions{}},
		{"tmux: no Kitty query, which would set the pane's title", "linux",
			map[string]string{"TMUX": "x", "TERM": "tmux-256color"}, QueryOptions{NoKitty: true}},
		{"tmux by TERM only", "darwin", map[string]string{"TERM": "screen-256color"}, QueryOptions{NoKitty: true}},
		{"WSL in Windows Terminal", "linux", wsl(map[string]string{"WT_SESSION": "x"}),
			QueryOptions{NoKitty: true, ConPTY: true, Grace: conPTYGrace}},
		{"WSL in WezTerm on Windows", "linux", wsl(map[string]string{"TERM_PROGRAM": "WezTerm"}),
			QueryOptions{NoKitty: true, ConPTY: true, Grace: conPTYGrace}},
		{"WSL in the classic console window", "linux", wsl(nil), QueryOptions{NoKitty: true, ConPTY: true}},
		{"WezTerm under WSLg", "linux", wsl(map[string]string{"TERM_PROGRAM": "WezTerm", "WEZTERM_PANE": "1"}), QueryOptions{}},
		{"Windows Terminal", "windows", map[string]string{"WT_SESSION": "x"},
			QueryOptions{NoKitty: true, ConPTY: true, Grace: conPTYGrace}},
		{"the classic console window", "windows", nil, QueryOptions{NoKitty: true, ConPTY: true}},
	} {
		goos = tt.goos
		want := tt.want
		want.Timeout = time.Second
		if got := QueryOptionsFor(func(k string) string { return tt.env[k] }, time.Second); got != want {
			t.Errorf("%s: %+v, want %+v", tt.name, got, want)
		}
	}
}

func TestDetectTerminalInWSL(t *testing.T) {
	onUnix(t)
	env := map[string]string{"WSL_DISTRO_NAME": "Ubuntu", "TERM": "xterm-256color", "TERM_PROGRAM": "WezTerm"}
	got := DetectTerminal(func(k string) string { return env[k] }, Replies{Answered: true})
	if got.Protocol != ITerm {
		t.Errorf("WezTerm on Windows seen from WSL: got %v (%s), want iterm", got.Protocol, got.Reason)
	}
	env["WEZTERM_PANE"] = "3"
	if got := DetectTerminal(func(k string) string { return env[k] }, Replies{Answered: true}); got.Protocol != Kitty {
		t.Errorf("WezTerm under WSLg: got %v (%s), want kitty", got.Protocol, got.Reason)
	}
	env = map[string]string{"WSL_DISTRO_NAME": "Ubuntu", "WT_SESSION": "x", "TERM": "xterm-256color"}
	got = DetectTerminal(func(k string) string { return env[k] }, Replies{Answered: true, Sixel: true, CellW: 10, CellH: 20})
	if got.Protocol != Sixel || !got.FixedSixelCell {
		t.Errorf("WSL in Windows Terminal: got %v fixed=%v (%s), want sixel on the fixed cell", got.Protocol, got.FixedSixelCell, got.Reason)
	}
}
