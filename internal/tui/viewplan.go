package tui

import (
	"image"
	"math"

	"github.com/codebyoketch/wa-cli/internal/termimg"
)

// viewPlan is what part of a picture the viewer shows, how big, and where.
type viewPlan struct {
	crop image.Rectangle // the part shown, in pixels of the upright picture
	w, h int             // its size on screen, in pixels (or half blocks)
	box  image.Rectangle // the cells it covers, counted from the area's top-left

	// zoom is how far zoomed in: 1 fits the whole picture on screen,
	// 2 shows it twice as big; maxZoom is as far as it goes.
	zoom, maxZoom float64
	// cx, cy is the middle of crop, as a fraction of the picture's width
	// and height: where a zoom keeps its centre.
	cx, cy float64
}

// planView decides what of a pw x ph picture to show in an area of cols x
// rows cells, each cw x ch pixels:
//
//   - at zoom 1 the whole picture fits the area, at no more than its own
//     size (a small picture isn't blown up to fill the screen);
//   - zoom z shows it z times that size, up to maxScale screen pixels per
//     picture pixel, and as much of it as fits, centred on cx, cy (as
//     fractions of the picture; a centre too near an edge is moved in, so
//     the screen is never left part empty when the picture could fill it);
//   - the result is centred in the area.
//
// It never returns an empty crop or size, whatever it is given.
func planView(pw, ph, cols, rows, cw, ch int, zoom, cx, cy, maxScale float64) viewPlan {
	pw, ph = max(pw, 1), max(ph, 1)
	cols, rows, cw, ch = max(cols, 1), max(rows, 1), max(cw, 1), max(ch, 1)
	aw, ah := cols*cw, rows*ch

	fit := math.Min(1, math.Min(float64(aw)/float64(pw), float64(ah)/float64(ph)))
	maxZoom := math.Max(1, maxScale/fit)
	if math.IsNaN(zoom) || zoom < 1 {
		zoom = 1
	}
	zoom = math.Min(zoom, maxZoom)
	p := viewPlan{zoom: zoom, maxZoom: maxZoom, cx: 0.5, cy: 0.5}

	if zoom == 1 {
		p.crop = image.Rect(0, 0, pw, ph)
		p.w, p.h = termimg.Fit(pw, ph, aw, ah)
	} else {
		s := fit * zoom
		// The part of the picture that fits the area at this scale.
		vw := min(pw, max(1, int(float64(aw)/s)))
		vh := min(ph, max(1, int(float64(ah)/s)))
		x0 := clampInt(roundInt(clampFrac(cx)*float64(pw)-float64(vw)/2), 0, pw-vw)
		y0 := clampInt(roundInt(clampFrac(cy)*float64(ph)-float64(vh)/2), 0, ph-vh)
		p.crop = image.Rect(x0, y0, x0+vw, y0+vh)
		p.w = min(aw, max(1, roundInt(float64(vw)*s)))
		p.h = min(ah, max(1, roundInt(float64(vh)*s)))
		p.cx = (float64(x0) + float64(vw)/2) / float64(pw)
		p.cy = (float64(y0) + float64(vh)/2) / float64(ph)
	}
	p.place(cols, rows, cw, ch)
	return p
}

// place centres the picture's cells in the area.
func (p *viewPlan) place(cols, rows, cw, ch int) {
	bc := min(cols, (p.w+cw-1)/cw)
	br := min(rows, (p.h+ch-1)/ch)
	c0, r0 := (cols-bc)/2, (rows-br)/2
	p.box = image.Rect(c0, r0, c0+bc, r0+br)
}

// limit shrinks the picture on screen to at most maxW x maxH pixels (a
// terminal's largest Sixel picture), keeping its shape and the part shown.
func (p *viewPlan) limit(maxW, maxH, cols, rows, cw, ch int) {
	if maxW <= 0 || maxH <= 0 || (p.w <= maxW && p.h <= maxH) {
		return
	}
	p.w, p.h = termimg.Fit(p.w, p.h, maxW, maxH)
	p.place(cols, rows, max(cw, 1), max(ch, 1))
}

// fitCells sizes the box for a terminal that stretches the picture over
// the cells it is given (Kitty or iTerm2 with the cell size unknown): as
// close to w x h as whole cells come, keeping the picture's shape with
// the cell shape assumed, within the area, and centred. The side that
// limits the picture is rounded and the other follows from it; rounding
// both up would stretch a long, thin picture by up to a cell.
func (p *viewPlan) fitCells(cols, rows, cw, ch int) {
	cols, rows, cw, ch = max(cols, 1), max(rows, 1), max(cw, 1), max(ch, 1)
	w, h := float64(max(p.w, 1)), float64(max(p.h, 1))
	var c, r int
	if heightLimited(p.w, p.h, cols, rows, cw, ch) {
		r = clampInt(roundInt(h/float64(ch)), 1, rows)
		c = clampInt(roundInt(float64(r*ch)*w/h/float64(cw)), 1, cols)
	} else {
		c = clampInt(roundInt(w/float64(cw)), 1, cols)
		r = clampInt(roundInt(float64(c*cw)*h/w/float64(ch)), 1, rows)
	}
	c0, r0 := (cols-c)/2, (rows-r)/2
	p.box = image.Rect(c0, r0, c0+c, r0+r)
}

// heightLimited reports whether a w x h picture in an area of cols x rows
// cells of cw x ch pixels is held back by the area's height: it is taller
// for its width than the area, or as tall as the area to within half a
// cell. So a picture that fills the area both ways (f, or zoomed in) is
// given its height, not its width, by a terminal that works out the other
// side itself: if the real cell's shape differs a little from the one
// assumed, the picture then comes out a little too wide, cut off at the
// right, instead of too tall, over the caption and off the screen.
func heightLimited(w, h, cols, rows, cw, ch int) bool {
	cols, rows, cw, ch = max(cols, 1), max(rows, 1), max(cw, 1), max(ch, 1)
	fw, fh := float64(max(w, 1)), float64(max(h, 1))
	return fh*float64(cols*cw) >= fw*float64(rows*ch) || 2*max(h, 1) >= 2*rows*ch-ch
}

// same reports whether q would put exactly the same thing on screen as p.
func (p viewPlan) same(q viewPlan) bool {
	return p.crop == q.crop && p.w == q.w && p.h == q.h && p.box == q.box
}

func roundInt(f float64) int { return int(math.Round(f)) }

func clampInt(n, lo, hi int) int { return max(lo, min(n, hi)) }

// clampFrac keeps f within 0..1 (NaN counts as the middle).
func clampFrac(f float64) float64 {
	if math.IsNaN(f) {
		return 0.5
	}
	return math.Max(0, math.Min(f, 1))
}
