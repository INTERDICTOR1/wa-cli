package termimg

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func TestMemSize(t *testing.T) {
	r := image.Rect(0, 0, 40, 30)
	for _, tt := range []struct {
		name string
		img  image.Image
		want int64
	}{
		{"RGBA", image.NewRGBA(r), 40 * 30 * 4},
		{"NRGBA", image.NewNRGBA(r), 40 * 30 * 4},
		{"Gray", image.NewGray(r), 40 * 30},
		{"YCbCr 4:2:0", image.NewYCbCr(r, image.YCbCrSubsampleRatio420), 40*30 + 2*20*15},
		{"YCbCr 4:4:4", image.NewYCbCr(r, image.YCbCrSubsampleRatio444), 3 * 40 * 30},
		{"Paletted", image.NewPaletted(r, color.Palette{color.Black, color.White}), 40*30 + 8},
		{"turned upright", Orient(image.NewRGBA(r), 6), 40 * 30 * 4},
		{"unknown kind", image.NewUniform(color.Black), math.MaxInt64},
	} {
		if got := MemSize(tt.img); got != tt.want {
			t.Errorf("%s: MemSize = %d, want %d", tt.name, got, tt.want)
		}
	}
}
