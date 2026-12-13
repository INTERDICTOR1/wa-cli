package termimg

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"testing"
)

// encodeGIFOnScreen is a one-frame GIF whose logical screen is w x h, holding
// frame (which may be smaller, and away from the corner).
func encodeGIFOnScreen(t *testing.T, w, h int, frame *image.Paletted) []byte {
	t.Helper()
	var buf bytes.Buffer
	err := gif.EncodeAll(&buf, &gif.GIF{
		Image:  []*image.Paletted{frame},
		Delay:  []int{0},
		Config: image.Config{ColorModel: frame.Palette, Width: w, Height: h},
	})
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A GIF whose first frame is smaller than its logical screen (encoders
// that trim transparent borders make these) decodes to the whole screen,
// the size Probe reports, with the frame in its place: pictures are
// planned for that size, and the frame alone would be stretched to it.
func TestDecodeGIFFrameOnItsScreen(t *testing.T) {
	red := color.RGBA{200, 0, 0, 255}
	palettes := map[string]color.Palette{
		"room for a clear colour": {red, color.RGBA{0, 0, 200, 255}},
		"a clear colour already":  {color.RGBA{}, red},
		"a full palette":          append(color.Palette{red}, make(color.Palette, 255)...),
	}
	for name, pal := range palettes {
		t.Run(name, func(t *testing.T) {
			for i, c := range pal {
				if c == nil {
					pal[i] = color.RGBA{uint8(i), uint8(i), uint8(i), 255}
				}
			}
			frame := image.NewPaletted(image.Rect(50, 40, 150, 60), pal)
			for i := range frame.Pix {
				frame.Pix[i] = uint8(pal.Index(red))
			}
			img, info, err := Decode(encodeGIFOnScreen(t, 200, 100, frame), 0)
			if err != nil {
				t.Fatal(err)
			}
			if info.Width != 200 || info.Height != 100 || img.Bounds() != image.Rect(0, 0, 200, 100) {
				t.Fatalf("info %dx%d, image %v; want 200x100 for both", info.Width, info.Height, img.Bounds())
			}
			for _, pt := range []image.Point{{50, 40}, {149, 59}, {100, 50}} {
				if r, g, b, a := img.At(pt.X, pt.Y).RGBA(); r>>8 != 200 || g != 0 || b != 0 || a>>8 != 255 {
					t.Errorf("at %v: %v, want the frame's red", pt, img.At(pt.X, pt.Y))
				}
			}
			for _, pt := range []image.Point{{0, 0}, {49, 40}, {150, 59}, {100, 60}, {199, 99}} {
				if _, _, _, a := img.At(pt.X, pt.Y).RGBA(); a != 0 {
					t.Errorf("at %v, outside the frame: %v, want transparent", pt, img.At(pt.X, pt.Y))
				}
			}
			// A byte a pixel, as the frame: a full palette has colours the
			// frame doesn't use, one of which becomes the clear one.
			if _, ok := img.(*image.Paletted); !ok {
				t.Errorf("came back as %T, want *image.Paletted", img)
			}
		})
	}

	// A frame that is the whole screen comes back as it was decoded.
	pal := color.Palette{red, color.RGBA{0, 0, 200, 255}}
	whole := image.NewPaletted(image.Rect(0, 0, 30, 20), pal)
	img, _, err := Decode(encodeGIFOnScreen(t, 30, 20, whole), 0)
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := img.(*image.Paletted); !ok || p.Bounds() != whole.Bounds() || len(p.Palette) != len(pal) {
		t.Errorf("a whole-screen frame came back as %T %v", img, img.Bounds())
	}
}

// A frame that uses all 256 colours of its palette leaves none for the
// clear part of the screen, which then takes four bytes a pixel while the
// frame is still held: more than Cost counts, so it is checked against the
// budget.
func TestDecodeGIFFrameWithEveryColour(t *testing.T) {
	pal := make(color.Palette, 256)
	for i := range pal {
		pal[i] = color.RGBA{uint8(i), 0, uint8(255 - i), 255}
	}
	frame := image.NewPaletted(image.Rect(50, 40, 150, 60), pal)
	for i := range frame.Pix {
		frame.Pix[i] = uint8(i % 256)
	}
	data := encodeGIFOnScreen(t, 200, 100, frame)

	img, _, err := Decode(data, 0)
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != image.Rect(0, 0, 200, 100) {
		t.Fatalf("image %v, want the 200x100 screen", img.Bounds())
	}
	for _, pt := range []image.Point{{50, 40}, {51, 40}, {149, 59}} {
		want := frame.At(pt.X, pt.Y)
		if r, g, b, a := img.At(pt.X, pt.Y).RGBA(); [4]uint32{r, g, b, a} != rgba(want) {
			t.Errorf("at %v: %v, want the frame's %v", pt, img.At(pt.X, pt.Y), want)
		}
	}
	if _, _, _, a := img.At(10, 10).RGBA(); a != 0 {
		t.Errorf("outside the frame: %v, want transparent", img.At(10, 10))
	}

	// Cost passes (the file and four bytes a screen pixel), but not with
	// the frame held as well.
	cost := Cost(200, 100, int64(len(data)), "gif")
	if _, _, err := Decode(data, cost); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Decode with the budget at Cost (%d): %v, want ErrTooLarge", cost, err)
	}
	if _, _, err := Decode(data, cost+100*20); err != nil {
		t.Errorf("Decode with room for the frame too: %v", err)
	}
}

func rgba(c color.Color) [4]uint32 {
	r, g, b, a := c.RGBA()
	return [4]uint32{r, g, b, a}
}
