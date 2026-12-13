package termimg

import (
	"runtime"
	"strconv"
	"strings"
)

// Protocol is a way to put pixels on a terminal.
type Protocol int

const (
	Blocks Protocol = iota // half blocks: works everywhere with 24-bit colour
	Sixel                  // real pixels, up to 256 colours: WriteSixel
	ITerm                  // the terminal decodes the file itself: WriteITerm
	Kitty                  // real pixels in full colour: WriteKitty
)

var protocolNames = [...]string{Blocks: "blocks", Sixel: "sixel", ITerm: "iterm", Kitty: "kitty"}

// String returns "blocks", "sixel", "iterm" or "kitty".
func (p Protocol) String() string {
	if p < 0 || int(p) >= len(protocolNames) {
		return "blocks"
	}
	return protocolNames[p]
}

// ParseProtocol is the inverse of String, ignoring case and surrounding
// space. Anything else, including "auto" and "", gives (Blocks, false): the
// caller should then ask Detect.
func ParseProtocol(s string) (Protocol, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	for p, name := range protocolNames {
		if s == name {
			return Protocol(p), true
		}
	}
	return Blocks, false
}

// Detect is DetectTerminal(getenv, Replies{}).Protocol: the best protocol
// going by the environment alone.
func Detect(getenv func(string) string) Protocol {
	return DetectTerminal(getenv, Replies{}).Protocol
}

// goos is runtime.GOOS; tests change it.
var goos = runtime.GOOS

// DetectTerminal works out how to draw pictures on the terminal from the
// environment (pass os.Getenv) and the terminal's answers to Query (zero
// Replies if it wasn't asked or didn't answer).
//
// What a terminal answers is what it can really do, and survives ssh,
// sudo and the like, which drop the environment; the environment is only
// gone by where it is more precise or there are no answers. In order:
//
//   - a multiplexer (see Multiplexer, or a name of "tmux ..."): it drops
//     Kitty and iTerm2 pictures (unless the user turned on passthrough) and
//     may draw Sixel itself. Sixel if it says it has it and is zellij, or
//     tmux that can be asked about the terminal it runs in (TMUX is set;
//     the caller should ask it). tmux says it has Sixel whenever it was
//     built with it, whatever its terminal can show, so tmux known only by
//     TERM or its name, as on a host reached by ssh from a tmux pane, gets
//     half blocks, as does any multiplexer without Sixel;
//   - iTerm2 (TERM_PROGRAM=iTerm.app, LC_TERMINAL=iTerm2, which ssh passes
//     on, or its name): its own protocol;
//   - a terminal that accepted the Kitty query: Kitty;
//   - WezTerm by name: Kitty (behind ConPTY: the iTerm protocol, as ConPTY
//     drops the others), and kitty or Ghostty by name: Kitty;
//   - VS Code behind ConPTY that lists Sixel (which it does only with images
//     turned on and a ConPTY new enough to pass its answers on): Kitty, the
//     one protocol it promises there, from version 1.110 (the Kitty query
//     isn't asked behind ConPTY);
//   - WT_SESSION, with no TERM_PROGRAM naming another terminal started
//     from it, if nothing answered: Windows Terminal, which draws Sixel
//     (since version 1.22) on a fixed grid of 10x20 pixels per cell
//     (FixedSixelCell);
//   - a terminal whose device attributes list Sixel: Sixel (Windows
//     Terminal 1.22 and later, VS Code with images turned on, foot,
//     mlterm, xterm started as a VT340, contour, ...);
//   - a terminal that answered without either: half blocks (Windows
//     Terminal before 1.22, the GNOME terminals, Alacritty, Apple's
//     Terminal, VS Code with images off);
//   - no answers: a TERM that mentions sixel, or mlterm or foot by
//     TERM_PROGRAM or TERM: Sixel; anything else half blocks, which only
//     need colour.
func DetectTerminal(getenv func(string) string, r Replies) Terminal {
	term, program, name := getenv("TERM"), getenv("TERM_PROGRAM"), r.Version
	t := Terminal{Replies: r}
	// TERM_PROGRAM is inherited by programs started from a terminal; tmux
	// sets its own, which says nothing about the terminal outside it.
	mux := Multiplexer(getenv) || strings.HasPrefix(name, "tmux ")
	if mux && program == "tmux" {
		program = ""
	}
	windowsTerminal := getenv("WT_SESSION") != "" && program == ""
	conpty := ConPTY(getenv)
	iterm := program == "iTerm.app" || strings.HasPrefix(name, "iTerm2 ") ||
		getenv("LC_TERMINAL") == "iTerm2" && program == ""
	wezterm := program == "WezTerm" || strings.HasPrefix(name, "WezTerm ")
	kitty := getenv("KITTY_WINDOW_ID") != "" || term == "xterm-kitty" ||
		program == "ghostty" || term == "xterm-ghostty" ||
		strings.HasPrefix(name, "kitty(") || strings.HasPrefix(name, "ghostty ")
	vscode := program == "vscode" || strings.HasPrefix(name, "xterm.js(")
	sixelByName := strings.Contains(term, "sixel") ||
		program == "mlterm" || program == "foot" ||
		strings.HasPrefix(term, "foot") || strings.HasPrefix(term, "mlterm")

	switch {
	case mux:
		t.Multiplexer = true
		t.FixedSixelCell = windowsTerminal
		switch {
		case !r.Sixel:
			t.Protocol, t.Reason = Blocks, "multiplexer without Sixel"
		case getenv("TMUX") != "":
			t.Protocol, t.Reason = Sixel, "tmux with Sixel"
		case getenv("ZELLIJ") != "":
			t.Protocol, t.Reason = Sixel, "zellij with Sixel"
		default:
			t.Protocol, t.Reason = Blocks, "multiplexer with Sixel that can't be asked about its terminal"
		}
	case iterm:
		t.Protocol, t.Reason = ITerm, "iTerm2"
	case r.Kitty:
		t.Protocol, t.Reason = Kitty, "answered the Kitty query"
	case wezterm && conpty:
		t.Protocol, t.Reason = ITerm, "WezTerm behind ConPTY"
	case wezterm, kitty:
		t.Protocol, t.Reason = Kitty, "Kitty terminal by name"
	case vscode && r.Sixel && conpty && vscodeHasKitty(getenv("TERM_PROGRAM_VERSION")):
		t.Protocol, t.Reason = Kitty, "VS Code behind ConPTY"
	case windowsTerminal && !r.Answered:
		t.Protocol, t.Reason, t.FixedSixelCell = Sixel, "Windows Terminal (not asked)", true
	case r.Sixel:
		t.Protocol, t.Reason, t.FixedSixelCell = Sixel, "device attributes list Sixel", windowsTerminal
	case r.Answered:
		t.Protocol, t.Reason = Blocks, "answered without a graphics protocol"
	case sixelByName:
		t.Protocol, t.Reason = Sixel, "Sixel terminal by name"
	default:
		t.Protocol, t.Reason = Blocks, "no graphics protocol found"
	}
	return t
}

// Multiplexer reports whether the environment getenv gives is that of a
// program inside a terminal multiplexer: tmux (TMUX, or a TERM of tmux*),
// GNU screen (STY, or a TERM of screen*, which tmux used before 2.1 too) or
// zellij (ZELLIJ). TERM survives ssh; the others don't.
func Multiplexer(getenv func(string) string) bool {
	term := getenv("TERM")
	return getenv("TMUX") != "" || getenv("STY") != "" || getenv("ZELLIJ") != "" ||
		strings.HasPrefix(term, "screen") || strings.HasPrefix(term, "tmux")
}

// ConPTY reports whether the terminal is a Windows one that reaches the
// program through ConPTY, the console's bridge to terminals: always for a
// Windows program; for one in WSL unless the environment names a terminal
// with a Linux pty of its own (kitty, Ghostty or WezTerm running under
// WSLg, or VS Code's Remote-WSL terminal, whose pty is on the Linux side).
// Windows Terminal, WezTerm and VS Code started on Windows pass their names
// into WSL through WSLENV, but not KITTY_WINDOW_ID, GHOSTTY_RESOURCES_DIR
// or WEZTERM_PANE.
//
// ConPTY drops Kitty's graphics commands, and released builds of it turn
// the answer to Kitty's query into a stray Alt+\ keypress, so the query
// isn't asked there (QueryOptions.NoKitty).
func ConPTY(getenv func(string) string) bool {
	if goos == "windows" {
		return true
	}
	if getenv("WSL_DISTRO_NAME") == "" && getenv("WSL_INTEROP") == "" {
		return false
	}
	term := getenv("TERM")
	linuxTerminal := getenv("KITTY_WINDOW_ID") != "" || term == "xterm-kitty" ||
		getenv("GHOSTTY_RESOURCES_DIR") != "" || term == "xterm-ghostty" ||
		getenv("WEZTERM_PANE") != "" || getenv("TERM_PROGRAM") == "vscode"
	return !linuxTerminal
}

// vscodeHasKitty reports whether VS Code of version v (its
// TERM_PROGRAM_VERSION, such as "1.110.2" or "1.112.0-insider") draws Kitty
// pictures: 1.110 and later do.
func vscodeHasKitty(v string) bool {
	major, rest, _ := strings.Cut(v, ".")
	minor, _, _ := strings.Cut(rest, ".")
	ma, err1 := strconv.Atoi(major)
	mi, err2 := strconv.Atoi(strings.TrimRightFunc(minor, func(r rune) bool { return r < '0' || r > '9' }))
	if err1 != nil || err2 != nil {
		return false
	}
	return ma > 1 || ma == 1 && mi >= 110
}
