package tui

import (
	"image"
	"math"
	"testing"

	"github.com/codebyoketch/wa-cli/internal/termimg"
)

func TestPlanViewFit(t *testing.T) {
	// A 1600x1000 photo on a 100x30-cell area of 10x20-pixel cells
	// (1000x600 pixels): height-limited, centred across.
	p := planView(1600, 1000, 100, 30, 10, 20, 1, 0.5, 0.5, 2)
	if p.crop != image.Rect(0, 0, 1600, 1000) {
		t.Errorf("crop %v, want the whole picture", p.crop)
	}
	if p.w != 960 || p.h != 600 {
		t.Errorf("size %dx%d, want 960x600", p.w, p.h)
	}
	if p.box != image.Rect(2, 0, 98, 30) {
		t.Errorf("box %v, want 96 columns centred, all 30 rows", p.box)
	}
	if p.zoom != 1 || math.Abs(p.maxZoom-2/0.6) > 1e-9 {
		t.Errorf("zoom %v of %v, want 1 of %v", p.zoom, p.maxZoom, 2/0.6)
	}

	// A small picture is shown at its own size, not blown up.
	p = planView(120, 80, 100, 30, 10, 20, 1, 0.5, 0.5, 2)
	if p.w != 120 || p.h != 80 || p.box != image.Rect(44, 13, 56, 17) {
		t.Errorf("small picture: %dx%d in %v", p.w, p.h, p.box)
	}
	if p.maxZoom != 2 {
		t.Errorf("small picture: max zoom %v, want 2 (maxScale)", p.maxZoom)
	}
}

func TestPlanViewZoom(t *testing.T) {
	// A tall screenshot, 1000x4000, on 1000x600 pixels: fit scale 0.15.
	p := planView(1000, 4000, 100, 30, 10, 20, 4, 0.5, 0.5, 2)
	// Scale 0.6: 1000 pixels across become 600 (all of the width shows),
	// and 600/0.6 = 1000 rows of the picture fit.
	if p.crop.Dx() != 1000 || p.crop.Dy() != 1000 {
		t.Errorf("crop %v, want 1000x1000", p.crop)
	}
	if p.w != 600 || p.h != 600 {
		t.Errorf("size %dx%d, want 600x600", p.w, p.h)
	}
	if p.crop.Min.Y != 1500 || math.Abs(p.cy-0.5) > 1e-9 {
		t.Errorf("crop %v, centre %v: want the middle", p.crop, p.cy)
	}

	// Moved to the top, and past the bottom (pulled back in).
	if p := planView(1000, 4000, 100, 30, 10, 20, 4, 0.5, 0, 2); p.crop.Min.Y != 0 || p.cy != 0.125 {
		t.Errorf("top: crop %v, cy %v", p.crop, p.cy)
	}
	if p := planView(1000, 4000, 100, 30, 10, 20, 4, 0.5, 7, 2); p.crop.Max.Y != 4000 || p.cy != 0.875 {
		t.Errorf("past the bottom: crop %v, cy %v", p.crop, p.cy)
	}

	// Zooming past maxScale stops there: 2 screen pixels per picture pixel.
	p = planView(1000, 4000, 100, 30, 10, 20, 1000, 0.5, 0.5, 2)
	if p.zoom != p.maxZoom || p.crop.Dx() != 500 || p.crop.Dy() != 300 || p.w != 1000 || p.h != 600 {
		t.Errorf("max zoom: zoom %v of %v, crop %v, size %dx%d", p.zoom, p.maxZoom, p.crop, p.w, p.h)
	}
}

func TestPlanViewNeverBreaks(t *testing.T) {
	// Whatever it is given, the plan is something that can be drawn: a
	// non-empty part of the picture, no bigger than the area, its cells
	// inside the area and enough of them for the pixels, and the shape of
	// the part kept.
	sizes := []int{1, 2, 3, 7, 64, 333, 1000, 4096, 30000}
	areas := [][2]int{{1, 1}, {2, 1}, {80, 24}, {300, 90}, {7, 200}}
	cells := [][2]int{{1, 2}, {10, 20}, {7, 15}, {24, 48}}
	zooms := []float64{-1, 0, 1, 1.5, 2, 4, 64, math.NaN(), math.Inf(1)}
	centres := []float64{-3, 0, 0.3, 1, 2, math.NaN()}
	for _, pw := range sizes {
		for _, ph := range sizes {
			for _, a := range areas {
				for _, c := range cells {
					for _, z := range zooms {
						for _, cc := range centres {
							checkPlan(t, pw, ph, a[0], a[1], c[0], c[1], z, cc)
						}
					}
				}
			}
		}
	}
}

func checkPlan(t *testing.T, pw, ph, cols, rows, cw, ch int, zoom, centre float64) {
	t.Helper()
	p := planView(pw, ph, cols, rows, cw, ch, zoom, centre, 1-centre, 2)
	aw, ah := cols*cw, rows*ch
	where := func() string {
		return image.Pt(pw, ph).String() + " in " + image.Pt(cols, rows).String() + "x" + image.Pt(cw, ch).String()
	}
	switch {
	case p.crop.Empty() || !p.crop.In(image.Rect(0, 0, pw, ph)):
		t.Fatalf("%s zoom %v: crop %v", where(), zoom, p.crop)
	case p.w < 1 || p.h < 1 || p.w > aw || p.h > ah:
		t.Fatalf("%s zoom %v: size %dx%d for an area of %dx%d", where(), zoom, p.w, p.h, aw, ah)
	case !p.box.In(image.Rect(0, 0, cols, rows)) || p.box.Empty():
		t.Fatalf("%s zoom %v: box %v", where(), zoom, p.box)
	case p.box.Dx()*cw < p.w || p.box.Dy()*ch < p.h:
		t.Fatalf("%s zoom %v: box %v too small for %dx%d", where(), zoom, p.box, p.w, p.h)
	case p.zoom < 1 || p.zoom > p.maxZoom || math.IsNaN(p.zoom):
		t.Fatalf("%s zoom %v: became %v of %v", where(), zoom, p.zoom, p.maxZoom)
	case p.cx < 0 || p.cx > 1 || p.cy < 0 || p.cy > 1:
		t.Fatalf("%s zoom %v: centre %v,%v", where(), zoom, p.cx, p.cy)
	}
	// The shape: within a pixel's rounding at each end.
	if p.crop.Dx() > 2 && p.crop.Dy() > 2 && p.w > 2 && p.h > 2 {
		want := float64(p.crop.Dx()) / float64(p.crop.Dy())
		lo := float64(p.w-1) / float64(p.h+1)
		hi := float64(p.w+1) / float64(max(1, p.h-1))
		if want < lo*0.99 || want > hi*1.01 {
			t.Fatalf("%s zoom %v: %v shown as %dx%d", where(), zoom, p.crop, p.w, p.h)
		}
	}
}

func TestPlanForSixel(t *testing.T) {
	info := termimg.Info{Width: 1000, Height: 4000, Orientation: 1}
	l := cellLayout{cw: 10, ch: 21, known: true, maxScale: 2}
	// 30 rows of 21 pixels are 630: a Sixel picture stops at 630/6*6 =
	// 630... and with 23 rows (483) at 480, so its last band of six can't
	// spill onto the next line.
	for _, rows := range []int{30, 23, 1} {
		p := planFor(info, termimg.Sixel, termimg.Terminal{}, l, 100, rows, 1, 0.5, 0.5)
		if p.h > rows*21/6*6 || p.h < 1 {
			t.Errorf("%d rows: picture %d pixels high", rows, p.h)
		}
	}
	// A terminal's own limit on Sixel pictures.
	tm := termimg.Terminal{Replies: termimg.Replies{SixelMaxW: 400, SixelMaxH: 300}}
	p := planFor(info, termimg.Sixel, tm, l, 100, 30, 4, 0.5, 0.5)
	if p.w > 400 || p.h > 300 {
		t.Errorf("past the terminal's limit: %dx%d", p.w, p.h)
	}
	// The same plan in another mode isn't limited.
	if p := planFor(info, termimg.Kitty, tm, l, 100, 30, 4, 0.5, 0.5); p.h != 630 {
		t.Errorf("kitty: %d pixels high, want all 630", p.h)
	}

	// A photo stored sideways is planned upright.
	sideways := termimg.Info{Width: 4000, Height: 1000, Orientation: 6}
	if p := planFor(sideways, termimg.Kitty, termimg.Terminal{}, l, 100, 30, 1, 0.5, 0.5); p.crop != image.Rect(0, 0, 1000, 4000) {
		t.Errorf("orientation 6: crop %v, want 1000x4000", p.crop)
	}
}

// Pictures drawn pixel for pixel (Sixel, Kitty with the cell size known)
// are kept to maxDrawPixels when planned, so the box and the centring are
// those of the picture really drawn: on a 5K screen a full-size photo
// would otherwise come out smaller than planned, stuck to the top-left.
func TestPlanForCapsPixelExactPictures(t *testing.T) {
	l := cellLayout{cw: 16, ch: 34, known: true, maxScale: 2}
	info := termimg.Info{Width: 4032, Height: 3024, Orientation: 1}
	for _, proto := range []termimg.Protocol{termimg.Kitty, termimg.Sixel} {
		for _, zoom := range []float64{1, 2} {
			p := planFor(info, proto, termimg.Terminal{}, l, 320, 85, zoom, 0.5, 0.5)
			if px := p.w * p.h; px > maxDrawPixels {
				t.Errorf("%v zoom %v: %dx%d is %d pixels, over %d", proto, zoom, p.w, p.h, px, maxDrawPixels)
			}
			cells := image.Rect(0, 0, (p.w+15)/16, (p.h+33)/34).Add(image.Pt((320-(p.w+15)/16)/2, (85-(p.h+33)/34)/2))
			if p.box != cells {
				t.Errorf("%v zoom %v: box %v, want %v, the cells of the %dx%d picture, centred", proto, zoom, p.box, cells, p.w, p.h)
			}
		}
	}
	// iTerm with the cell size known is sent its size in pixels and scales
	// the picture itself: its plan isn't cut down.
	if p := planFor(info, termimg.ITerm, termimg.Terminal{}, l, 320, 85, 2, 0.5, 0.5); p.w*p.h <= maxDrawPixels {
		t.Errorf("iterm: %dx%d, want the whole screen", p.w, p.h)
	}
}

// With the cell size unknown, the terminal stretches the picture over the
// cells it is given, so those cells keep the picture's shape: a long,
// thin picture isn't made a cell taller by rounding up.
func TestPlanForCellsKeepTheShape(t *testing.T) {
	l := cellLayout{cw: 10, ch: 20, maxScale: 2}
	tests := []struct{ pw, ph, cols, rows int }{
		{4000, 410, 80, 23},
		{4000, 530, 80, 23},
		{4000, 410, 120, 39},
		{1600, 1200, 80, 23},
		{1080, 2400, 80, 23},
		{1200, 1600, 80, 23},
		{30, 30, 80, 23},
		{5000, 10, 80, 23},
		{10, 5000, 80, 23},
	}
	for _, proto := range []termimg.Protocol{termimg.Kitty, termimg.ITerm} {
		for _, tt := range tests {
			info := termimg.Info{Width: tt.pw, Height: tt.ph, Orientation: 1}
			for _, zoom := range []float64{1, 2.5} {
				p := planFor(info, proto, termimg.Terminal{}, l, tt.cols, tt.rows, zoom, 0.3, 0.7)
				b := p.box
				if b.Min.X < 0 || b.Min.Y < 0 || b.Max.X > tt.cols || b.Max.Y > tt.rows || b.Empty() {
					t.Fatalf("%v %dx%d zoom %v: box %v outside %dx%d", proto, tt.pw, tt.ph, zoom, b, tt.cols, tt.rows)
				}
				if dx, dy := b.Min.X-(tt.cols-b.Max.X), b.Min.Y-(tt.rows-b.Max.Y); dx < -1 || dx > 1 || dy < -1 || dy > 1 {
					t.Errorf("%v %dx%d zoom %v: box %v not centred in %dx%d", proto, tt.pw, tt.ph, zoom, b, tt.cols, tt.rows)
				}
				// Within half a cell of the shape, the most whole cells
				// can manage, wherever a cell isn't the whole side.
				want := float64(p.w) / float64(p.h)
				got := float64(b.Dx()*l.cw) / float64(b.Dy()*l.ch)
				slack := max(0.5/float64(b.Dx()), 0.5/float64(b.Dy())) * 1.05
				if b.Dx() > 1 && b.Dy() > 1 && (got/want > 1+slack || want/got > 1+slack) {
					t.Errorf("%v %dx%d zoom %v: %v cells are %.3f wide for each high, the picture %.3f", proto, tt.pw, tt.ph, zoom, b, got, want)
				}
			}
		}
	}
}
