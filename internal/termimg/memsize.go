package termimg

import (
	"image"
	"math"
)

// MemSize is about how many bytes of memory a decoded image holds, seen
// through Orient or not. It is the largest int64 for a kind of image no
// decoder here returns, whose size isn't known.
func MemSize(img image.Image) int64 {
	if v, ok := img.(*oriented); ok {
		img = v.src
	}
	switch p := img.(type) {
	case *image.YCbCr:
		return int64(len(p.Y) + len(p.Cb) + len(p.Cr))
	case *image.NYCbCrA:
		return int64(len(p.Y) + len(p.Cb) + len(p.Cr) + len(p.A))
	case *image.RGBA:
		return int64(len(p.Pix))
	case *image.NRGBA:
		return int64(len(p.Pix))
	case *image.RGBA64:
		return int64(len(p.Pix))
	case *image.NRGBA64:
		return int64(len(p.Pix))
	case *image.Gray:
		return int64(len(p.Pix))
	case *image.Gray16:
		return int64(len(p.Pix))
	case *image.CMYK:
		return int64(len(p.Pix))
	case *image.Paletted:
		return int64(len(p.Pix) + 4*len(p.Palette))
	}
	return math.MaxInt64
}
