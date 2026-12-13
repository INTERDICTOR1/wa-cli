package termimg

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
)

// Render loads the image file at path if it fits budget (see Load), turns
// it upright, cuts out crop (in pixels of the upright picture; an empty crop
// means all of it) and scales that to exactly w x h. Only the result stays
// allocated once it returns.
func Render(path string, crop image.Rectangle, w, h int, budget int64) (*image.RGBA, Info, error) {
	if w <= 0 || h <= 0 {
		return nil, Info{}, fmt.Errorf("termimg: invalid output size %dx%d", w, h)
	}
	img, info, err := Load(path, budget)
	if err != nil {
		return nil, info, err
	}
	img = Orient(img, info.Orientation)
	if !crop.Empty() {
		part := Crop(img, crop)
		if part == nil {
			return nil, info, fmt.Errorf("termimg: %v is outside the %v picture", crop, img.Bounds().Size())
		}
		img = part
	}
	return Scale(img, w, h), info, nil
}

// rawMagic starts the output of WriteRaw.
const rawMagic = "WAIMG\x00\x01\n"

// WriteRaw writes img as plain pixels: rawMagic, the width and height as
// big-endian 32-bit numbers, then the rows of 8-bit premultiplied RGBA. It
// is how a child process hands a rendered picture back (see ReadRaw).
func WriteRaw(w io.Writer, img *image.RGBA) error {
	if img == nil || img.Rect.Empty() {
		return errEmptyImage
	}
	bw := bufio.NewWriterSize(w, 64<<10)
	var hdr [len(rawMagic) + 8]byte
	copy(hdr[:], rawMagic)
	binary.BigEndian.PutUint32(hdr[len(rawMagic):], uint32(img.Rect.Dx()))
	binary.BigEndian.PutUint32(hdr[len(rawMagic)+4:], uint32(img.Rect.Dy()))
	bw.Write(hdr[:])
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		o := img.PixOffset(img.Rect.Min.X, y)
		bw.Write(img.Pix[o : o+4*img.Rect.Dx()])
	}
	return bw.Flush() // a write error sticks to bw and comes back here
}

// ReadRaw reads what WriteRaw wrote. A picture of more than maxPixels
// pixels, or of no pixels, is refused before anything is allocated for it.
func ReadRaw(r io.Reader, maxPixels int) (*image.RGBA, error) {
	var hdr [len(rawMagic) + 8]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, fmt.Errorf("termimg: reading raw picture header: %w", err)
	}
	if string(hdr[:len(rawMagic)]) != rawMagic {
		return nil, errors.New("termimg: not a raw picture")
	}
	w := int64(binary.BigEndian.Uint32(hdr[len(rawMagic):]))
	h := int64(binary.BigEndian.Uint32(hdr[len(rawMagic)+4:]))
	// Each side on its own first, so that the product can't overflow.
	if limit := int64(maxPixels); w <= 0 || h <= 0 || w > limit || h > limit || w*h > limit {
		return nil, fmt.Errorf("termimg: raw picture of %dx%d pixels refused (at most %d)", w, h, maxPixels)
	}
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	if _, err := io.ReadFull(r, img.Pix); err != nil {
		return nil, fmt.Errorf("termimg: reading raw picture: %w", err)
	}
	return img, nil
}
