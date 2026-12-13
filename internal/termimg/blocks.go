package termimg

import (
	"image"
	"strconv"
	"strings"
)

// Colors is how many colours a terminal can show, which decides how
// HalfBlocksIn writes them.
type Colors int

const (
	// TrueColor is 24-bit colour: ESC [ 38;2;r;g;b m. Nearly every
	// terminal of the last decade has it.
	TrueColor Colors = iota
	// Colors256 is the xterm palette of 256: ESC [ 38;5;n m. For terminals
	// without 24-bit colour, such as macOS's Terminal before macOS 26 and
	// xterm in its default build, which misread or approximate 38;2.
	Colors256
)

// HalfBlocks draws img in at most cols x rows terminal cells using "▀" (the
// upper half block: the text colour paints the top pixel of a cell, the
// background colour the bottom one) with 24-bit colour sequences. A cell is
// taken to be twice as tall as wide, so it holds two square pixels and the
// picture keeps its shape. A small picture is not enlarged.
//
// It returns the lines joined with "\n" (no trailing newline). Every line
// ends with "\x1b[0m" and has the same visible width. A colour sequence is
// written only when the colour differs from the cell before. Transparent
// pixels are composited on black. An empty image gives "".
func HalfBlocks(img image.Image, cols, rows int) string {
	return HalfBlocksIn(img, cols, rows, TrueColor)
}

// HalfBlocksIn is HalfBlocks for a terminal with the given colours. With
// Colors256 every pixel becomes the nearest colour of the 6x6x6 cube or the
// grey ramp of the xterm palette (entries 16 to 255; the first 16 are left
// out because each terminal theme redefines them).
func HalfBlocksIn(img image.Image, cols, rows int, colors Colors) string {
	if img == nil || cols <= 0 || rows <= 0 {
		return ""
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return ""
	}
	w, h := Fit(b.Dx(), b.Dy(), cols, 2*rows)
	h += h & 1 // whole cells: two pixels each (2*rows is even, so this still fits)
	px := Scale(img, w, h)

	// colour turns a pixel into what is compared and written: 0xRRGGBB, or
	// a palette entry.
	colour, fgKind, bgKind, appendColour := func(p []byte) int32 {
		return int32(p[0])<<16 | int32(p[1])<<8 | int32(p[2])
	}, "38;2;", "48;2;", appendRGB
	if colors == Colors256 {
		colour = func(p []byte) int32 { return int32(xterm256(p[0], p[1], p[2])) }
		fgKind, bgKind = "38;5;", "48;5;"
		appendColour = func(dst []byte, c int32) []byte { return strconv.AppendUint(dst, uint64(c), 10) }
	}

	var sb strings.Builder
	sb.Grow(w * (h / 2) * 24)
	seq := make([]byte, 0, 48)
	for y := 0; y < h; y += 2 {
		if y > 0 {
			sb.WriteByte('\n')
		}
		top := px.Pix[y*px.Stride : y*px.Stride+4*w]
		bot := px.Pix[(y+1)*px.Stride : (y+1)*px.Stride+4*w]
		// Each line starts from the terminal's default colours, which no
		// pixel is assumed to match: -1 is "nothing set yet".
		fg, bg := int32(-1), int32(-1)
		for x := 0; x < 4*w; x += 4 {
			t, u := colour(top[x:x+3]), colour(bot[x:x+3])
			if t != fg || u != bg {
				// One sequence can set both: ESC [ 38;2;r;g;b ; 48;2;r;g;b m
				seq = append(seq[:0], "\x1b["...)
				if t != fg {
					seq = appendColour(append(seq, fgKind...), t)
					fg = t
				}
				if u != bg {
					if len(seq) > 2 {
						seq = append(seq, ';')
					}
					seq = appendColour(append(seq, bgKind...), u)
					bg = u
				}
				seq = append(seq, 'm')
				sb.Write(seq)
			}
			sb.WriteString("▀")
		}
		sb.WriteString("\x1b[0m")
	}
	return sb.String()
}

// cubeLevels are the six intensities of each channel in the xterm colour
// cube (palette entries 16 to 231).
var cubeLevels = [6]int32{0, 95, 135, 175, 215, 255}

// xterm256 returns the entry of the xterm palette nearest to a colour: from
// the 6x6x6 cube or from the 24 greys (232 to 255, 8 to 238 in steps of 10),
// whichever is closer. Entries 0-15 are never used: themes redefine them.
func xterm256(r, g, b uint8) uint8 {
	level := func(v uint8) int32 { // the nearest of cubeLevels
		switch {
		case v < 48:
			return 0
		case v < 115:
			return 1
		}
		return min(int32(v-35)/40, 5)
	}
	dist := func(r2, g2, b2 int32) int32 {
		dr, dg, db := int32(r)-r2, int32(g)-g2, int32(b)-b2
		return channelWeight[0]*dr*dr + channelWeight[1]*dg*dg + channelWeight[2]*db*db
	}
	ri, gi, bi := level(r), level(g), level(b)
	cube := dist(cubeLevels[ri], cubeLevels[gi], cubeLevels[bi])

	// The grey nearest to the colour, 0..23: the one nearest to its mean
	// weighted as in dist, which is what minimises dist. Grey k is 8+10k, so
	// k = round((sum/total-8)/10) = floor((sum-3*total)/(10*total)), worked
	// out in one go to avoid rounding twice.
	w := channelWeight
	sum, total := w[0]*int32(r)+w[1]*int32(g)+w[2]*int32(b), w[0]+w[1]+w[2]
	gr := int32(0)
	if sum > 3*total {
		gr = min((sum-3*total)/(10*total), 23)
	}
	v := 8 + 10*gr
	if dist(v, v, v) < cube {
		return uint8(232 + gr)
	}
	return uint8(16 + 36*ri + 6*gi + bi)
}

// appendRGB appends colour c (0xRRGGBB) as "r;g;b".
func appendRGB(dst []byte, c int32) []byte {
	dst = strconv.AppendUint(dst, uint64(c>>16&0xFF), 10)
	dst = append(dst, ';')
	dst = strconv.AppendUint(dst, uint64(c>>8&0xFF), 10)
	dst = append(dst, ';')
	return strconv.AppendUint(dst, uint64(c&0xFF), 10)
}
