package termimg

import "image"

// Crop returns the part of img inside r, where r is measured from img's
// top-left pixel (0, 0) whatever img.Bounds().Min is. r is clipped to the
// picture; nothing left gives nil.
//
// The result shares img's pixels: it is a view, not a copy, so cutting a
// window out of a freshly decoded 12-megapixel photo costs nothing. That
// holds for a picture turned upright by Orient too: the window is cut from
// the stored pixels and turned again, so Scale keeps reading them directly.
// An image of a kind that can't be cut without copying is returned whole,
// with its own bounds, which callers detect by comparing sizes.
func Crop(img image.Image, r image.Rectangle) image.Image {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	r = r.Intersect(image.Rect(0, 0, b.Dx(), b.Dy()))
	if r.Empty() {
		return nil
	}
	if r == image.Rect(0, 0, b.Dx(), b.Dy()) {
		return img
	}
	if v, ok := img.(*oriented); ok {
		// An orientation turns rectangles into rectangles: the stored
		// window is the one spanned by the stored places of r's corners.
		w, h := v.b.Dx(), v.b.Dy()
		x0, y0 := storedXY(v.o, r.Min.X, r.Min.Y, w, h)
		x1, y1 := storedXY(v.o, r.Max.X-1, r.Max.Y-1, w, h)
		stored := image.Rect(min(x0, x1), min(y0, y1), max(x0, x1)+1, max(y0, y1)+1)
		src := Crop(v.src, stored)
		if src == nil || src.Bounds().Size() != stored.Size() {
			return img
		}
		return &oriented{src: src, o: v.o, b: src.Bounds()}
	}
	s, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return img
	}
	return s.SubImage(r.Add(b.Min))
}
