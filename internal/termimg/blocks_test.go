package termimg

import (
	"image"
	"image/color"
	"strconv"
	"strings"
	"testing"
)

// blockCell is one terminal cell of a half-block picture: the colour of its
// top pixel (the text colour) and of its bottom pixel (the background).
type blockCell struct{ top, bottom color.RGBA }

// parseBlocks reads HalfBlocks output back the way a terminal would. It
// fails the test on anything but 24-bit colour sequences, "▀" and the reset
// at the end of each line; on a cell drawn before both colours are set; and
// on a sequence that sets a colour to what it already is (colours are to be
// sent only when they change). It returns the cells line by line, and how
// many colour sequences there were.
func parseBlocks(t *testing.T, s string) (lines [][]blockCell, sequences int) {
	t.Helper()
	for n, line := range strings.Split(s, "\n") {
		rest, ok := strings.CutSuffix(line, "\x1b[0m")
		if !ok {
			t.Fatalf("line %d doesn't end with a reset: %q", n, line)
		}
		var cells []blockCell
		var fg, bg *color.RGBA
		for rest != "" {
			if after, ok := strings.CutPrefix(rest, "▀"); ok {
				if fg == nil || bg == nil {
					t.Fatalf("line %d: a cell before both colours are set", n)
				}
				cells = append(cells, blockCell{*fg, *bg})
				rest = after
				continue
			}
			after, ok := strings.CutPrefix(rest, "\x1b[")
			end := strings.IndexByte(after, 'm')
			if !ok || end < 0 {
				t.Fatalf("line %d: unexpected %q", n, rest[:min(len(rest), 20)])
			}
			sequences++
			var params []int
			for _, p := range strings.Split(after[:end], ";") {
				v, err := strconv.Atoi(p)
				if err != nil || v < 0 || v > 255 {
					t.Fatalf("line %d: bad sequence %q", n, after[:end])
				}
				params = append(params, v)
			}
			if len(params) == 0 || len(params)%5 != 0 {
				t.Fatalf("line %d: bad sequence %q", n, after[:end])
			}
			for ; len(params) > 0; params = params[5:] {
				c := color.RGBA{uint8(params[2]), uint8(params[3]), uint8(params[4]), 255}
				var which **color.RGBA
				switch {
				case params[0] == 38 && params[1] == 2:
					which = &fg
				case params[0] == 48 && params[1] == 2:
					which = &bg
				default:
					t.Fatalf("line %d: bad sequence %q", n, after[:end])
				}
				if *which != nil && **which == c {
					t.Fatalf("line %d: colour %v set again though it didn't change", n, c)
				}
				*which = &c
			}
			rest = after[end+1:]
		}
		lines = append(lines, cells)
	}
	return lines, sequences
}

func TestHalfBlocksShape(t *testing.T) {
	tests := []struct {
		name       string
		img        image.Image
		cols, rows int // the space offered
		wantCols   int // the cells used
		wantRows   int
	}{
		{"wide", gradient(400, 100), 40, 20, 40, 5},
		{"tall", gradient(100, 400), 40, 20, 10, 20},
		{"square", gradient(300, 300), 80, 24, 48, 24},
		{"square in a narrow space", gradient(300, 300), 10, 24, 10, 5},
		{"fits exactly", gradient(64, 24), 32, 12, 32, 6},
		{"exactly the pixels offered", gradient(32, 24), 32, 12, 32, 12},
		{"small: not enlarged", gradient(16, 16), 32, 12, 16, 8},
		{"odd height: last cell filled", gradient(10, 5), 32, 12, 10, 3},
		{"one pixel", gradient(1, 1), 10, 10, 1, 1},
		{"one row of pixels", gradient(50, 1), 10, 10, 10, 1},
		{"one column of pixels", gradient(1, 50), 10, 10, 1, 10},
		{"one cell offered", gradient(300, 200), 1, 1, 1, 1},
		{"a JPEG's pixels", photoYCbCr(800, 600, image.YCbCrSubsampleRatio420), 200, 60, 160, 60},
		{"turned on its side", Orient(gradient(400, 100), 6), 40, 20, 10, 20},
		{"window on a larger image", gradient(400, 300).SubImage(image.Rect(100, 100, 300, 200)), 50, 50, 50, 13},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := HalfBlocks(tt.img, tt.cols, tt.rows)
			if strings.HasSuffix(out, "\n") || strings.HasPrefix(out, "\n") {
				t.Error("output starts or ends with a newline")
			}
			lines, _ := parseBlocks(t, out)
			if len(lines) != tt.wantRows {
				t.Fatalf("%d lines, want %d", len(lines), tt.wantRows)
			}
			// The cells are exactly the picture scaled to two pixels
			// per cell.
			want := Scale(tt.img, tt.wantCols, 2*tt.wantRows)
			for y, cells := range lines {
				if len(cells) != tt.wantCols {
					t.Fatalf("line %d is %d cells wide, want %d", y, len(cells), tt.wantCols)
				}
				for x, c := range cells {
					top, bottom := want.RGBAAt(x, 2*y), want.RGBAAt(x, 2*y+1)
					top.A, bottom.A = 255, 255
					if c.top != top || c.bottom != bottom {
						t.Fatalf("cell %d,%d = %v over %v, want %v over %v", x, y, c.top, c.bottom, top, bottom)
					}
				}
			}
		})
	}
}

func TestHalfBlocksEmpty(t *testing.T) {
	img := gradient(10, 10)
	for name, got := range map[string]string{
		"nil image":     HalfBlocks(nil, 10, 10),
		"no pixels":     HalfBlocks(image.NewRGBA(image.Rect(5, 5, 5, 9)), 10, 10),
		"no columns":    HalfBlocks(img, 0, 10),
		"no rows":       HalfBlocks(img, 10, 0),
		"negative size": HalfBlocks(img, -1, -1),
	} {
		if got != "" {
			t.Errorf("%s: %q, want nothing", name, got)
		}
	}
}

func TestHalfBlocksColours(t *testing.T) {
	// One flat colour: a single sequence per line sets both colours.
	flat := image.NewRGBA(image.Rect(0, 0, 3, 4))
	for i := 0; i < len(flat.Pix); i += 4 {
		copy(flat.Pix[i:], []byte{255, 128, 0, 255})
	}
	line := "\x1b[38;2;255;128;0;48;2;255;128;0m▀▀▀\x1b[0m"
	if got, want := HalfBlocks(flat, 80, 24), line+"\n"+line; got != want {
		t.Errorf("flat image:\n%q\nwant\n%q", got, want)
	}

	// Columns of colour over a flat bottom: only the text colour changes,
	// and only where the column changes.
	img := image.NewRGBA(image.Rect(0, 0, 6, 2))
	for x := 0; x < 6; x++ {
		img.SetRGBA(x, 0, color.RGBA{uint8(x / 2 * 100), 7, 9, 255})
		img.SetRGBA(x, 1, color.RGBA{1, 2, 3, 255})
	}
	want := "\x1b[38;2;0;7;9;48;2;1;2;3m▀▀" + "\x1b[38;2;100;7;9m▀▀" + "\x1b[38;2;200;7;9m▀▀" + "\x1b[0m"
	if got := HalfBlocks(img, 80, 24); got != want {
		t.Errorf("columns:\n%q\nwant\n%q", got, want)
	}

	// And the other way round: only the background changes.
	for x := 0; x < 6; x++ {
		img.SetRGBA(x, 1, img.RGBAAt(x, 0))
		img.SetRGBA(x, 0, color.RGBA{1, 2, 3, 255})
	}
	want = "\x1b[38;2;1;2;3;48;2;0;7;9m▀▀" + "\x1b[48;2;100;7;9m▀▀" + "\x1b[48;2;200;7;9m▀▀" + "\x1b[0m"
	if got := HalfBlocks(img, 80, 24); got != want {
		t.Errorf("rows:\n%q\nwant\n%q", got, want)
	}

	// A busy picture: as many sequences as there are changes of colour,
	// counting the start of each line. parseBlocks has already refused
	// sequences that change nothing; this refuses changes that are missing.
	busy := photo(40, 30)
	lines, sequences := parseBlocks(t, HalfBlocks(busy, 40, 15))
	changes := 0
	for _, cells := range lines {
		for x, c := range cells {
			if x == 0 || c != cells[x-1] {
				changes++
			}
		}
	}
	if sequences != changes {
		t.Errorf("%d colour sequences for %d changes of colour", sequences, changes)
	}

	// Transparent pixels are black; half-transparent ones darker.
	n := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	n.SetNRGBA(0, 0, color.NRGBA{255, 255, 255, 0})
	n.SetNRGBA(1, 0, color.NRGBA{255, 255, 255, 128})
	n.SetNRGBA(0, 1, color.NRGBA{200, 100, 50, 255})
	n.SetNRGBA(1, 1, color.NRGBA{200, 100, 50, 0})
	lines, _ = parseBlocks(t, HalfBlocks(n, 10, 10))
	got := lines[0]
	black := color.RGBA{0, 0, 0, 255}
	if got[0].top != black || got[1].bottom != black || got[0].bottom != (color.RGBA{200, 100, 50, 255}) || got[1].top != (color.RGBA{128, 128, 128, 255}) {
		t.Errorf("transparency: %v", got)
	}
}

// palette256 is the xterm palette's entries 16-255 as the terminal shows
// them.
func palette256(n int) [3]int32 {
	if n >= 232 {
		v := int32(8 + 10*(n-232))
		return [3]int32{v, v, v}
	}
	n -= 16
	return [3]int32{cubeLevels[n/36], cubeLevels[n/6%6], cubeLevels[n%6]}
}

func TestXterm256(t *testing.T) {
	known := map[[3]uint8]uint8{
		{0, 0, 0}:       16,
		{255, 255, 255}: 231,
		{255, 0, 0}:     196,
		{0, 255, 0}:     46,
		{0, 0, 255}:     21,
		{95, 135, 175}:  67,
		{128, 128, 128}: 244,
		{8, 8, 8}:       232,
		{238, 238, 238}: 255,
	}
	for c, want := range known {
		if got := xterm256(c[0], c[1], c[2]); got != want {
			t.Errorf("xterm256(%v) = %d, want %d", c, got, want)
		}
	}
	// Whatever the colour, the entry chosen is as near as any (by the
	// same weighted distance), and never one of the theme's 16.
	dist := func(c [3]uint8, p [3]int32) int32 {
		d := [3]int32{int32(c[0]) - p[0], int32(c[1]) - p[1], int32(c[2]) - p[2]}
		return channelWeight[0]*d[0]*d[0] + channelWeight[1]*d[1]*d[1] + channelWeight[2]*d[2]*d[2]
	}
	for r := 0; r < 256; r += 5 {
		for g := 0; g < 256; g += 7 {
			for b := 0; b < 256; b += 3 {
				c := [3]uint8{uint8(r), uint8(g), uint8(b)}
				got := int(xterm256(c[0], c[1], c[2]))
				if got < 16 {
					t.Fatalf("xterm256(%v) = %d, one of the theme colours", c, got)
				}
				best := int32(1 << 30)
				for n := 16; n < 256; n++ {
					best = min(best, dist(c, palette256(n)))
				}
				if d := dist(c, palette256(got)); d > best {
					t.Fatalf("xterm256(%v) = %d at distance %d, the nearest is at %d", c, got, d, best)
				}
			}
		}
	}
}

func TestHalfBlocks256(t *testing.T) {
	img := photo(64, 40)
	out := HalfBlocksIn(img, 32, 10, Colors256)
	if strings.Contains(out, "38;2;") || strings.Contains(out, "48;2;") {
		t.Fatal("24-bit colour in 256-colour output")
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 10 {
		t.Fatalf("%d lines, want 10", len(lines))
	}
	for n, line := range lines {
		rest, ok := strings.CutSuffix(line, "\x1b[0m")
		if !ok {
			t.Fatalf("line %d doesn't end with a reset", n)
		}
		cells, fgSet, bgSet := 0, false, false
		for rest != "" {
			if after, ok := strings.CutPrefix(rest, "▀"); ok {
				if !fgSet || !bgSet {
					t.Fatalf("line %d: a cell before both colours are set", n)
				}
				cells++
				rest = after
				continue
			}
			after, ok := strings.CutPrefix(rest, "\x1b[")
			end := strings.IndexByte(after, 'm')
			if !ok || end < 0 {
				t.Fatalf("line %d: unexpected %q", n, rest[:min(len(rest), 20)])
			}
			params := strings.Split(after[:end], ";")
			if len(params)%3 != 0 {
				t.Fatalf("line %d: bad sequence %q", n, after[:end])
			}
			for ; len(params) > 0; params = params[3:] {
				v, err := strconv.Atoi(params[2])
				if params[1] != "5" || err != nil || v < 16 || v > 255 {
					t.Fatalf("line %d: bad sequence %q", n, after[:end])
				}
				switch params[0] {
				case "38":
					fgSet = true
				case "48":
					bgSet = true
				default:
					t.Fatalf("line %d: bad sequence %q", n, after[:end])
				}
			}
			rest = after[end+1:]
		}
		if cells != 32 {
			t.Fatalf("line %d: %d cells, want 32", n, cells)
		}
	}
	// A flat picture: one sequence per line, setting both colours.
	flat := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := range flat.Pix {
		flat.Pix[i] = []uint8{255, 0, 0, 255}[i%4]
	}
	if got, want := HalfBlocksIn(flat, 4, 2, Colors256), "\x1b[38;5;196;48;5;196m▀▀▀▀\x1b[0m\n\x1b[38;5;196;48;5;196m▀▀▀▀\x1b[0m"; got != want {
		t.Errorf("flat red = %q, want %q", got, want)
	}
	if HalfBlocksIn(img, 32, 10, TrueColor) != HalfBlocks(img, 32, 10) {
		t.Error("HalfBlocksIn with TrueColor differs from HalfBlocks")
	}
}
