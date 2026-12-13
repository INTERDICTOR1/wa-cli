package termimg

import (
	"image"
	"image/draw"
	"testing"
)

// materialize copies any image into a plain RGBA with bounds at (0, 0).
func materialize(img image.Image) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
	return out
}

func TestCropMatchesCopy(t *testing.T) {
	sources := map[string]image.Image{
		"RGBA":                gradient(37, 23),
		"RGBA window":         gradient(80, 60).SubImage(image.Rect(11, 7, 48, 30)),
		"YCbCr 4:2:0":         photoYCbCr(37, 23, image.YCbCrSubsampleRatio420),
		"YCbCr 4:2:0 window":  photoYCbCr(80, 60, image.YCbCrSubsampleRatio420).SubImage(image.Rect(11, 7, 48, 30)),
		"YCbCr 4:2:2":         photoYCbCr(37, 23, image.YCbCrSubsampleRatio422),
		"grey":                image.NewGray(image.Rect(0, 0, 37, 23)),
		"pixels by At only":   atOnly{gradient(37, 23)},
		"16 bits per channel": deepGradient(37, 23),
	}
	rects := []image.Rectangle{
		image.Rect(0, 0, 1, 1),
		image.Rect(3, 2, 20, 17),
		image.Rect(5, 0, 6, 23), // one column, full height
		image.Rect(0, 9, 23, 10),
		image.Rect(1, 1, 22, 22),
	}
	for name, src := range sources {
		for o := 1; o <= 8; o++ {
			img := Orient(src, o)
			ref := materialize(img)
			for _, r := range rects {
				r = r.Intersect(ref.Bounds())
				if r.Empty() {
					continue
				}
				got := Crop(img, r)
				if _, isAtOnly := src.(atOnly); isAtOnly {
					// Can't be cut without a copy: comes back whole.
					if got != img {
						t.Errorf("%s: Crop of an uncuttable image did not return it whole", name)
					}
					continue
				}
				if got == nil {
					t.Fatalf("%s o=%d %v: Crop = nil", name, o, r)
				}
				if got.Bounds().Size() != r.Size() {
					t.Fatalf("%s o=%d %v: size %v, want %v", name, o, r, got.Bounds().Size(), r.Size())
				}
				for y := 0; y < r.Dy(); y++ {
					for x := 0; x < r.Dx(); x++ {
						if a, b := rgbaAt(got, x, y), rgbaAt(ref, r.Min.X+x, r.Min.Y+y); a != b {
							t.Fatalf("%s o=%d %v: pixel %d,%d = %v, want %v", name, o, r, x, y, a, b)
						}
					}
				}
			}
		}
	}
}

// Scaling a window of an oriented photo must give what scaling a copy of
// that window gives: the fast paths read the cut stored pixels directly.
func TestCropThenScale(t *testing.T) {
	for name, src := range map[string]image.Image{
		"RGBA":        photo(120, 90),
		"YCbCr 4:2:0": photoYCbCr(120, 90, image.YCbCrSubsampleRatio420),
	} {
		for o := 1; o <= 8; o++ {
			img := Orient(src, o)
			// Odd coordinates: the window starts in the middle of the
			// colour samples of a 4:2:0 picture.
			r := image.Rect(11, 7, 71, 51).Intersect(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
			for _, size := range []image.Point{r.Size(), {31, 23}, {7, 90}} {
				got := Scale(Crop(img, r), size.X, size.Y)
				want := Scale(materialize(img).SubImage(r), size.X, size.Y)
				tol := 0 // the RGBA path reads the very same numbers
				if _, isJPEG := src.(*image.YCbCr); isJPEG {
					// Colour planes are resampled at their own
					// resolution, which a copy through At can't match
					// exactly (see TestScaleSubImage, TestOrientThenScale).
					tol = 8
				}
				if d := worstRGBADiff(got, want); d > tol {
					t.Errorf("%s o=%d to %v: scaled window differs from a scaled copy by %d, want at most %d", name, o, size, d, tol)
				}
			}
		}
	}
}

func TestCropEdgeCases(t *testing.T) {
	img := gradient(20, 10)
	if Crop(nil, image.Rect(0, 0, 5, 5)) != nil {
		t.Error("Crop(nil) is not nil")
	}
	for _, r := range []image.Rectangle{{}, image.Rect(20, 0, 30, 10), image.Rect(-5, -5, 0, 0), image.Rect(3, 3, 3, 8)} {
		if got := Crop(img, r); got != nil {
			t.Errorf("Crop(%v) = %v, want nil", r, got.Bounds())
		}
	}
	if got := Crop(img, image.Rect(0, 0, 20, 10)); got != image.Image(img) {
		t.Error("cropping to the whole picture made a new image")
	}
	if got := Crop(img, image.Rect(-10, -10, 100, 100)); got != image.Image(img) {
		t.Error("a window larger than the picture was not clipped to the whole picture")
	}
	if got := Crop(img, image.Rect(15, 5, 40, 40)); got.Bounds().Size() != image.Pt(5, 5) {
		t.Errorf("clipped window has size %v, want 5x5", got.Bounds().Size())
	}
	// A view, not a copy.
	sub := Crop(img, image.Rect(2, 2, 6, 6)).(*image.RGBA)
	if &sub.Pix[0] != &img.Pix[img.PixOffset(2, 2)] {
		t.Error("Crop copied the pixels")
	}
}
