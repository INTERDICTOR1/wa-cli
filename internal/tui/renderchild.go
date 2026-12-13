package tui

import (
	"context"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/codebyoketch/wa-cli/internal/termimg"
)

// RenderCommand is the hidden `wa` subcommand that runs RenderImage.
const RenderCommand = "render-image"

// renderBudget is how much memory decoding one photo may take in the
// render-image child: far more than the TUI allows itself, since the child
// exits, and gives all of it back, as soon as the picture is out.
const renderBudget = 1 << 30

// maxRenderSide is the largest picture side RenderImage makes.
const maxRenderSide = 1 << 14

// renderTimeout bounds a render-image child.
const renderTimeout = 2 * time.Minute

// RenderImage is the child-process side of drawing a photo too big to
// decode within the TUI's memory budget (an HD photo saved progressively
// needs about 90 MB). args are the file, the part of the upright picture
// to draw as x0 y0 x1 y1 in pixels (all zero: the whole picture) and the
// width and height to scale that to; the picture is written to w in
// termimg's raw format (termimg.WriteRaw).
//
// Doing it in a process of its own keeps the TUI lean: memory a process
// has used is not all given back to the system.
func RenderImage(args []string, w io.Writer) error {
	if len(args) != 7 {
		return fmt.Errorf("want 7 arguments (file x0 y0 x1 y1 width height), got %d", len(args))
	}
	var n [6]int
	for i, s := range args[1:] {
		v, err := strconv.Atoi(s)
		if err != nil {
			return fmt.Errorf("argument %d: %w", i+2, err)
		}
		n[i] = v
	}
	crop := image.Rect(n[0], n[1], n[2], n[3])
	width, height := n[4], n[5]
	if width < 1 || height < 1 || width > maxRenderSide || height > maxRenderSide {
		return fmt.Errorf("invalid picture size %dx%d", width, height)
	}
	img, _, err := termimg.Render(args[0], crop, width, height, renderBudget)
	if err != nil {
		return err
	}
	return termimg.WriteRaw(w, img)
}

// renderElsewhere draws crop of the photo at path, scaled to w x h, in a
// render-image child process. A variable, so tests can stand in for it.
var renderElsewhere = func(ctx context.Context, path string, crop image.Rectangle, w, h int) (*image.RGBA, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, renderTimeout)
	defer cancel()
	// "--": a file name starting with "-" mustn't be taken for an option.
	cmd := exec.CommandContext(ctx, exe, RenderCommand, "--", path,
		itoa(crop.Min.X), itoa(crop.Min.Y), itoa(crop.Max.X), itoa(crop.Max.Y), itoa(w), itoa(h))
	stderr := &cappedBuffer{max: 4 << 10}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	img, readErr := termimg.ReadRaw(stdout, w*h)
	if readErr != nil {
		cancel() // it may be stuck writing what is no longer read
	}
	waitErr := cmd.Wait()
	if readErr == nil && waitErr == nil {
		return img, nil
	}
	why := childError(stderr.String())
	if strings.Contains(why, termimg.ErrTooLarge.Error()) {
		return nil, fmt.Errorf("%s: %w", strings.TrimSuffix(why, ": "+termimg.ErrTooLarge.Error()), termimg.ErrTooLarge)
	}
	err = waitErr
	if err == nil {
		err = readErr
	}
	if why != "" {
		return nil, fmt.Errorf("%s (%w)", why, err)
	}
	return nil, err
}

// childError is the reason a failed render-image gave on stderr: the
// last "Error: ..." line, which is cobra's. Failing that (a crash), the
// first line of Go's report, "panic: ...", "fatal error: ..." or the
// runtime's own line before it ("runtime: out of memory: ..."), not the
// stack below it; failing that, the first line. A warning wa printed while
// starting (about a config file it couldn't read, say) is never the
// reason; with nothing else, the reason is "" (killed, say).
func childError(stderr string) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(lines[i]), "Error:"); ok {
			return strings.TrimSpace(rest)
		}
	}
	first := ""
	for _, line := range lines {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || strings.HasPrefix(line, "wa: warning:"):
			continue
		case strings.HasPrefix(line, "runtime:"), strings.HasPrefix(line, "panic:"),
			strings.HasPrefix(line, "fatal error:"), strings.HasPrefix(line, "wa: fatal:"):
			return line
		case first == "":
			first = line
		}
	}
	return first
}

// cappedBuffer keeps the first max bytes written to it and drops the rest.
type cappedBuffer struct {
	b   []byte
	max int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if room := c.max - len(c.b); room > 0 {
		c.b = append(c.b, p[:min(len(p), room)]...)
	}
	return len(p), nil
}

func (c *cappedBuffer) String() string { return string(c.b) }
