package tui

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codebyoketch/wa-cli/internal/termimg"
)

// TestMain lets the test binary stand in for wa as the render-image child:
// renderElsewhere runs os.Executable(), which in tests is this binary.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == RenderCommand {
		args := os.Args[2:]
		if len(args) > 0 && args[0] == "--" {
			args = args[1:]
		}
		if err := RenderImage(args, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err) // as cobra reports it
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// writePhoto saves a w x h JPEG with a gradient, so that every part of it
// differs, and returns its path.
func writePhoto(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 255 / max(1, w-1)), uint8(y * 255 / max(1, h-1)), 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeHugePNG saves a PNG that says it is w x h pixels: decoding it would
// take more memory than any budget allows, so nothing gets that far.
func writeHugePNG(t *testing.T, dir string, w, h uint32) string {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	chunk := func(kind string, data []byte) {
		_ = binary.Write(&b, binary.BigEndian, uint32(len(data)))
		b.WriteString(kind)
		b.Write(data)
		_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(kind), data...)))
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 6 // 8 bits, RGBA
	chunk("IHDR", ihdr)
	chunk("IEND", nil)
	path := filepath.Join(dir, "huge.png")
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRenderElsewhere(t *testing.T) {
	if testing.Short() {
		t.Skip("runs child processes")
	}
	dir := t.TempDir()
	// A name that starts with "-" must not be taken for an option.
	path := writePhoto(t, dir, "-photo.jpg", 64, 48)
	for _, tt := range []struct {
		name string
		crop image.Rectangle
		w, h int
	}{
		{"whole", image.Rectangle{}, 32, 24},
		{"part", image.Rect(16, 12, 48, 36), 16, 12},
		{"blown up", image.Rect(0, 0, 8, 6), 40, 30},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		got, err := renderElsewhere(ctx, path, tt.crop, tt.w, tt.h)
		cancel()
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		want, _, err := termimg.Render(path, tt.crop, tt.w, tt.h, termimg.DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		if got.Bounds() != want.Bounds() || !bytes.Equal(got.Pix, want.Pix) {
			t.Errorf("%s: the child drew %v, not what drawing here gives (%v)", tt.name, got.Bounds(), want.Bounds())
		}
	}
}

func TestRenderElsewhereErrors(t *testing.T) {
	if testing.Short() {
		t.Skip("runs child processes")
	}
	dir := t.TempDir()
	ctx := context.Background()

	// Too big even for the child: reported as such, so the viewer can say
	// so instead of showing an error.
	huge := writeHugePNG(t, dir, 40000, 40000)
	_, err := renderElsewhere(ctx, huge, image.Rectangle{}, 100, 100)
	if !errors.Is(err, termimg.ErrTooLarge) {
		t.Errorf("huge picture: %v, want ErrTooLarge", err)
	}

	// Anything else comes back with the child's reason.
	_, err = renderElsewhere(ctx, filepath.Join(dir, "missing.jpg"), image.Rectangle{}, 10, 10)
	if err == nil || errors.Is(err, termimg.ErrTooLarge) || !strings.Contains(err.Error(), "missing.jpg") {
		t.Errorf("missing file: %v, want an error naming it", err)
	}

	// A cancelled drawing doesn't wait for the child.
	path := writePhoto(t, dir, "p.jpg", 64, 48)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	start := time.Now()
	if _, err := renderElsewhere(cancelled, path, image.Rectangle{}, 32, 24); err == nil {
		t.Error("cancelled: no error")
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("cancelled: took %v", d)
	}
}

func TestRenderImageArguments(t *testing.T) {
	dir := t.TempDir()
	path := writePhoto(t, dir, "p.jpg", 20, 10)
	var out bytes.Buffer
	for _, args := range [][]string{
		nil,
		{path, "0", "0", "0", "0", "10"},          // too few
		{path, "0", "0", "0", "0", "10", "x"},     // not a number
		{path, "0", "0", "0", "0", "0", "10"},     // no width
		{path, "0", "0", "0", "0", "10", "-5"},    // negative
		{path, "0", "0", "0", "0", "99999", "10"}, // too wide
	} {
		out.Reset()
		if err := RenderImage(args, &out); err == nil {
			t.Errorf("RenderImage(%q) accepted", args)
		}
	}
	out.Reset()
	if err := RenderImage([]string{path, "0", "0", "0", "0", "10", "5"}, &out); err != nil {
		t.Fatal(err)
	}
	img, err := termimg.ReadRaw(&out, 50)
	if err != nil || img.Bounds().Dx() != 10 || img.Bounds().Dy() != 5 {
		t.Errorf("RenderImage drew %v (%v), want 10x5", img.Bounds(), err)
	}
}

// A photo too big to decode within the viewer's budget is drawn by the
// child, and isn't kept.
func TestDrawJobRendersTooBigPhotosElsewhere(t *testing.T) {
	if testing.Short() {
		t.Skip("runs child processes")
	}
	path := writePhoto(t, t.TempDir(), "big.jpg", 64, 48)
	realBudget := viewBudget
	viewBudget = 1 << 10
	t.Cleanup(func() { viewBudget = realBudget })

	j := drawJob{path: path, stop: newStopper(), ctx: context.Background()}
	img, keep, err := j.render(image.Rect(0, 0, 32, 24), 16, 12)
	if err != nil {
		t.Fatal(err)
	}
	if keep != nil {
		t.Error("a photo over the budget was kept")
	}
	if img.Bounds().Dx() != 16 || img.Bounds().Dy() != 12 {
		t.Errorf("drew %v, want 16x12", img.Bounds())
	}

	// A drawing stopped while the child works ends as stopped.
	stub := renderElsewhere
	t.Cleanup(func() { renderElsewhere = stub })
	renderElsewhere = func(ctx context.Context, path string, crop image.Rectangle, w, h int) (*image.RGBA, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	j = drawJob{path: path, stop: newStopper(), ctx: context.Background()}
	go func() {
		time.Sleep(20 * time.Millisecond)
		j.stop.stop()
	}()
	if _, _, err := j.render(image.Rectangle{}, 16, 12); !errors.Is(err, errDrawStopped) {
		t.Errorf("stopped while the child works: %v, want errDrawStopped", err)
	}
}

func TestCappedBuffer(t *testing.T) {
	c := &cappedBuffer{max: 5}
	for _, s := range []string{"abc", "defg", "hij"} {
		if n, err := c.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", s, n, err)
		}
	}
	if c.String() != "abcde" {
		t.Errorf("kept %q, want abcde", c.String())
	}
}

// The reason a render-image child gave: cobra's error, even when wa warned
// about something first; for a crash, its first line.
func TestChildError(t *testing.T) {
	tests := []struct{ stderr, want string }{
		{"Error: decoding png image: bad\n", "decoding png image: bad"},
		{"wa: warning: parsing config file: x.json — using defaults for this run (bad)\n" +
			"Error: 40000x40000 png needs about 6104 MB: " + termimg.ErrTooLarge.Error() + "\n",
			"40000x40000 png needs about 6104 MB: " + termimg.ErrTooLarge.Error()},
		{"panic: boom\n\ngoroutine 1 [running]:\nmain.main()\n\t/x/main.go:5 +0x1d\n", "panic: boom"},
		{"wa: warning: parsing config file: x.json — using defaults for this run (bad)\n" +
			"panic: boom\n\ngoroutine 1 [running]:\nmain.main()\n", "panic: boom"},
		{"wa: warning: parsing config file: x.json — using defaults for this run (bad)\n" +
			"runtime: out of memory: cannot allocate 578813952-byte block (7995392 in use)\n" +
			"fatal error: out of memory\n\ngoroutine 1 [running]:\n",
			"runtime: out of memory: cannot allocate 578813952-byte block (7995392 in use)"},
		{"wa: warning: parsing config file: x.json — using defaults for this run (bad)\n", ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := childError(tt.stderr); got != tt.want {
			t.Errorf("childError(%q) = %q, want %q", tt.stderr, got, tt.want)
		}
	}
}
