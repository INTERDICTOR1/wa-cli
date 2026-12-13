package termimg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"testing"
)

func TestRender(t *testing.T) {
	src := photo(90, 60)
	path := writeTemp(t, "photo.png", encodePNG(t, src))

	// All of it.
	got, info, err := Render(path, image.Rectangle{}, 45, 30, 0)
	if err != nil {
		t.Fatal(err)
	}
	if info.Width != 90 || info.Height != 60 || got.Rect.Size() != image.Pt(45, 30) {
		t.Fatalf("info %+v, result %v", info, got.Rect)
	}
	if d := worstRGBADiff(got, Scale(src, 45, 30)); d != 0 {
		t.Errorf("whole picture differs from Scale by %d", d)
	}

	// A window, enlarged.
	r := image.Rect(10, 5, 40, 25)
	got, _, err = Render(path, r, 60, 40, 0)
	if err != nil {
		t.Fatal(err)
	}
	if d := worstRGBADiff(got, Scale(src.SubImage(r), 60, 40)); d != 0 {
		t.Errorf("window differs from Scale of the window by %d", d)
	}

	// Errors.
	if _, _, err := Render(path, image.Rect(200, 200, 300, 300), 10, 10, 0); err == nil {
		t.Error("a window outside the picture gave no error")
	}
	if _, _, err := Render(path, image.Rectangle{}, 0, 10, 0); err == nil {
		t.Error("an empty output size gave no error")
	}
	if _, _, err := Render(path, image.Rectangle{}, 10, 10, 1000); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a tiny budget gave %v, want ErrTooLarge", err)
	}
}

// A photo stored sideways (EXIF orientation 6) is cut and scaled upright.
func TestRenderOriented(t *testing.T) {
	src := photo(64, 48)
	jpg := withSegments(encodeJPEG(t, src), byte(0xE1), exifBlock(binary.BigEndian, 6, 3))
	path := writeTemp(t, "sideways.jpg", jpg)
	got, info, err := Render(path, image.Rect(0, 0, 48, 32), 24, 16, 0)
	if err != nil {
		t.Fatal(err)
	}
	if info.Orientation != 6 || got.Rect.Size() != image.Pt(24, 16) {
		t.Fatalf("orientation %d, result %v", info.Orientation, got.Rect)
	}
	img, _, err := Load(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := Scale(materialize(Orient(img, 6)).SubImage(image.Rect(0, 0, 48, 32)), 24, 16)
	if d := worstRGBADiff(got, want); d > 8 {
		t.Errorf("differs from a turned copy by %d", d)
	}
}

func TestRawRoundTrip(t *testing.T) {
	src := photo(37, 23)
	window := gradient(80, 60).SubImage(image.Rect(5, 7, 30, 19)).(*image.RGBA)
	for name, img := range map[string]*image.RGBA{"photo": src, "window with a stride": window} {
		var buf bytes.Buffer
		if err := WriteRaw(&buf, img); err != nil {
			t.Fatal(err)
		}
		got, err := ReadRaw(&buf, 37*23)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.Rect.Size() != img.Rect.Size() {
			t.Fatalf("%s: size %v, want %v", name, got.Rect.Size(), img.Rect.Size())
		}
		for y := 0; y < img.Rect.Dy(); y++ {
			for x := 0; x < img.Rect.Dx(); x++ {
				if a, b := got.RGBAAt(x, y), rgbaAt(img, x, y); a != b {
					t.Fatalf("%s: pixel %d,%d = %v, want %v", name, x, y, a, b)
				}
			}
		}
	}
}

func TestRawRefuses(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteRaw(&buf, photo(100, 100)); err != nil {
		t.Fatal(err)
	}
	full := buf.Bytes()
	if _, err := ReadRaw(bytes.NewReader(full), 100*100-1); err == nil {
		t.Error("a picture over the pixel limit was accepted")
	}
	if _, err := ReadRaw(bytes.NewReader(full[:len(full)-1]), 100*100); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("a truncated picture gave %v", err)
	}
	if _, err := ReadRaw(bytes.NewReader([]byte("GIF89a......")), 100); err == nil {
		t.Error("something else was accepted")
	}
	zero := append([]byte(rawMagic), 0, 0, 0, 0, 0, 0, 0, 5)
	if _, err := ReadRaw(bytes.NewReader(zero), 100); err == nil {
		t.Error("a picture 0 pixels wide was accepted")
	}
	huge := append([]byte(rawMagic), 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF)
	if _, err := ReadRaw(bytes.NewReader(huge), 1<<30); err == nil {
		t.Error("an absurd size was accepted")
	}
	if err := WriteRaw(io.Discard, nil); err == nil {
		t.Error("WriteRaw(nil) gave no error")
	}
}
