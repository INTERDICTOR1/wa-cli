package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/muesli/termenv"
	"golang.org/x/term"

	"github.com/codebyoketch/wa-cli/internal/termimg"
)

// queryTimeout bounds the wait for the terminal's answers at start-up.
// Terminals answer within milliseconds; only one that never answers (or a
// very slow remote connection) makes it wait this long.
const queryTimeout = 1500 * time.Millisecond

// setTerminal finds out how to draw photos on the terminal: asks it what
// it can do where that is possible, and goes by the environment otherwise.
// configured is the imageProtocol setting; anything but a protocol's name
// ("auto") means detect. It must run before Bubble Tea starts reading the
// terminal.
func (o *Options) setTerminal(configured string, in, out *os.File, getenv func(string) string) {
	var replies termimg.Replies
	if shouldQuery(configured, getenv) {
		r, err := termimg.Query(in, out, termimg.QueryOptionsFor(getenv, queryTimeout))
		if err != nil {
			dlog("terminal query: %v", err)
		}
		replies = r
	}
	tmux := sync.OnceValues(askTmux)
	t := chooseTerminal(configured, getenv, replies, tmux)
	if out != nil && isTerminal(out) {
		o.TTY = out
		o.Colors = colorsOf(termenv.NewOutput(out).ColorProfile(), t, getenv, tmux)
	} else {
		o.Colors = termimg.Colors256
	}
	t.CheckTTY(o.TTY)
	o.Terminal = t
	cw, ch, known := t.CellSize(t.Protocol, o.TTY)
	dlog("photos: %v (%s); cell %dx%d known=%v; replies %+v; multiplexer=%v; colours=%v",
		t.Protocol, t.Reason, cw, ch, known, t.Replies, t.Multiplexer, o.Colors)
}

// chooseTerminal is DetectTerminal, overruled by the imageProtocol setting
// configured, and checked with tmux, which answers for itself: it says it
// has Sixel whenever it was built with it, whatever the terminal around it
// can show. The tmux argument asks tmux about that terminal (askTmux).
func chooseTerminal(configured string, getenv func(string) string, r termimg.Replies, tmux func() (tmuxClient, error)) termimg.Terminal {
	t := termimg.DetectTerminal(getenv, r)
	if p, ok := termimg.ParseProtocol(configured); ok {
		if p != t.Protocol {
			t.Protocol, t.Reason = p, "imageProtocol setting"
		}
		return t
	}
	if t.Multiplexer && t.Protocol == termimg.Sixel && getenv("TMUX") != "" {
		c, err := tmux()
		switch {
		case err != nil:
			t.Protocol, t.Reason = termimg.Blocks, "tmux, its terminal's features unknown: "+err.Error()
		case !slices.Contains(c.features, "sixel"):
			t.Protocol, t.Reason = termimg.Blocks, "tmux in a terminal without Sixel"
		case c.cellW <= 0 || c.cellH <= 0:
			// tmux passes a Sixel picture on only when it knows the size
			// of its terminal's cells in pixels; otherwise it shows a box
			// of + in its place. Inside WSL, and in VS Code, the terminal's
			// pixel size never reaches tmux.
			t.Protocol, t.Reason = termimg.Blocks, "tmux that doesn't know its terminal's cell size"
		}
	}
	return t
}

// tmuxClient is what tmux knows of the terminal of the client it runs in.
type tmuxClient struct {
	// features is client_termfeatures: "256", "RGB", "sixel", ...
	features []string
	// cellW, cellH are the size of a cell in pixels (client_cell_width,
	// client_cell_height, tmux 3.4 and later); 0 when tmux doesn't know.
	cellW, cellH int
}

// askTmux asks the tmux the program runs in about its client's terminal.
func askTmux() (tmuxClient, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmux", "display-message", "-p",
		"#{client_termfeatures}|#{client_cell_width}|#{client_cell_height}").Output()
	if err != nil {
		return tmuxClient{}, err
	}
	return parseTmuxClient(string(out))
}

// parseTmuxClient reads askTmux's answer: features|width|height. A tmux
// that doesn't know a format prints nothing for it.
func parseTmuxClient(s string) (tmuxClient, error) {
	parts := strings.Split(strings.TrimSpace(s), "|")
	if len(parts) != 3 {
		return tmuxClient{}, fmt.Errorf("unexpected answer from tmux: %q", s)
	}
	var c tmuxClient
	for _, f := range strings.Split(parts[0], ",") {
		if f = strings.TrimSpace(f); f != "" {
			c.features = append(c.features, f)
		}
	}
	c.cellW, _ = strconv.Atoi(strings.TrimSpace(parts[1]))
	c.cellH, _ = strconv.Atoi(strings.TrimSpace(parts[2]))
	return c, nil
}

// shouldQuery reports whether the terminal is worth asking: not when the
// imageProtocol setting (configured) is blocks, which needs nothing from it;
// not a dumb one; not the Linux console, which can't draw pictures anyway;
// and not GNU screen, which neither answers for the terminal nor passes
// pictures on. Windows consoles have no TERM.
func shouldQuery(configured string, getenv func(string) string) bool {
	if p, ok := termimg.ParseProtocol(configured); ok && p == termimg.Blocks {
		return false
	}
	if getenv("STY") != "" {
		return false
	}
	switch getenv("TERM") {
	case "dumb", "linux":
		return false
	case "":
		return goos == "windows"
	}
	return true
}

// goos is runtime.GOOS; tests change it.
var goos = runtime.GOOS

// colorsOf is how many colours half blocks may use on the terminal t, whose
// colour profile by its environment (termenv) is profile: 24-bit colour
// where that profile says so, or where the terminal shows it is a modern
// one, which all have it: it answered the Kitty graphics query or listed
// Sixel, gave its name (XTVERSION), or is named by the environment as
// iTerm2, Windows Terminal, VS Code, WezTerm or Ghostty. ssh passes on
// neither COLORTERM nor TERM_PROGRAM, but the answers survive it.
//
// In a multiplexer those answers and names are its own, or those of the
// terminal it was started from: only tmux knows whether its terminal has
// 24-bit colour (the RGB feature).
//
// Anything else gets the 256 colours nearly every terminal has (Apple's
// Terminal before macOS 26, xterm, the Linux console, which maps them to
// its 16).
func colorsOf(profile termenv.Profile, t termimg.Terminal, getenv func(string) string, tmux func() (tmuxClient, error)) termimg.Colors {
	if profile == termenv.TrueColor {
		return termimg.TrueColor
	}
	if t.Multiplexer {
		if getenv("TMUX") != "" {
			if c, err := tmux(); err == nil && slices.Contains(c.features, "RGB") {
				return termimg.TrueColor
			}
		}
		return termimg.Colors256
	}
	switch program := getenv("TERM_PROGRAM"); {
	case program == "Apple_Terminal" || getenv("TERM") == "linux":
		return termimg.Colors256
	case t.Replies.Kitty || t.Replies.Sixel || t.Replies.Version != "",
		getenv("LC_TERMINAL") == "iTerm2", getenv("WT_SESSION") != "",
		program == "iTerm.app", program == "vscode", program == "WezTerm", program == "ghostty":
		return termimg.TrueColor
	}
	return termimg.Colors256
}

// isTerminal reports whether f is a terminal (a console on Windows).
func isTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }
