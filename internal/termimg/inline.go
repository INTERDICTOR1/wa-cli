package termimg

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"image"
	"io"
	"strconv"
)

// WriteITerm writes an iTerm2 inline-image escape (also understood by
// WezTerm and others):
//
//	ESC ] 1337 ; File = name=<base64>;size=<bytes>;width=<cells>;height=<cells>;
//	                    preserveAspectRatio=1;doNotMoveCursor=1;inline=1 :
//	                    <the file in base64> BEL
//
// The terminal decodes the file itself (so it must be a format it knows:
// JPEG, PNG, GIF...) and fits it into widthCells x heightCells cells, keeping
// its shape. A width or height of zero or less lets the terminal choose that
// side. With doNotMoveCursor, WezTerm clips a picture that comes out a row
// taller than the rows left instead of scrolling the screen to fit it;
// terminals that don't know the key ignore it.
//
// Exactly size bytes are read from r and encoded on the way through, a chunk
// at a time. If r ends early the escape is still closed, so the terminal is
// not left waiting, and an error is returned.
func WriteITerm(w io.Writer, r io.Reader, size int64, name string, widthCells, heightCells int) error {
	return writeITerm(w, r, size, name, iTermSize(widthCells, ""), iTermSize(heightCells, ""))
}

// WriteITermPixels is WriteITerm with the size in pixels: device pixels on
// iTerm2 (those of the screen, not the points macOS lays windows out in,
// with its default of showing pictures at Retina resolution), so that a
// picture of exactly that size is shown pixel for pixel.
func WriteITermPixels(w io.Writer, r io.Reader, size int64, name string, widthPx, heightPx int) error {
	return writeITerm(w, r, size, name, iTermSize(widthPx, "px"), iTermSize(heightPx, "px"))
}

// iTermSize is a width or height argument: n followed by unit, or "auto"
// for n <= 0.
func iTermSize(n int, unit string) string {
	if n <= 0 {
		return "auto"
	}
	return strconv.Itoa(n) + unit
}

func writeITerm(w io.Writer, r io.Reader, size int64, name, width, height string) error {
	if size < 0 {
		return fmt.Errorf("termimg: invalid file size %d", size)
	}
	bw := bufio.NewWriterSize(w, 32<<10)
	bw.WriteString("\x1b]1337;File=")
	if name != "" {
		bw.WriteString("name=" + base64.StdEncoding.EncodeToString([]byte(name)) + ";")
	}
	fmt.Fprintf(bw, "size=%d;width=%s;height=%s;preserveAspectRatio=1;doNotMoveCursor=1;inline=1:", size, width, height)

	// A write error sticks to bw and comes back from Flush, so the
	// results of the writes in between need no checking.
	enc := base64.NewEncoder(base64.StdEncoding, bw)
	n, copyErr := io.CopyBuffer(enc, io.LimitReader(r, size), make([]byte, 24<<10))
	enc.Close()
	bw.WriteByte('\a')
	if err := bw.Flush(); err != nil {
		return err
	}
	if copyErr != nil {
		return copyErr
	}
	if n != size {
		return fmt.Errorf("termimg: the file ended after %d of %d bytes: %w", n, size, io.ErrUnexpectedEOF)
	}
	return nil
}

// WriteKitty writes img using the Kitty graphics protocol (Kitty, Ghostty,
// WezTerm, Konsole): the raw pixels, three bytes each (f=24), or four with
// straight alpha (f=32) when the image may have transparency, in base64,
// split over escapes of at most 4096 characters:
//
//	ESC _G a=T,f=24,s=<width>,v=<height>,q=2,m=1 ; <base64> ESC \
//	ESC _G m=1 ; <base64> ESC \       (as many as needed)
//	ESC _G m=0 ; <base64> ESC \       (the last one)
//
// a=T means transmit and show at the cursor; q=2 tells the terminal not to
// answer, since an answer would arrive as keyboard input. img is shown at
// its own size, so scale it first. The escapes are produced as the rows are
// read, never built in memory whole.
func WriteKitty(w io.Writer, img image.Image) error {
	return writeKitty(w, img, 0, 0, 0, false)
}

// WriteKittyCells is WriteKitty for a full-screen picture. It also sends:
//
//   - C=1, so the cursor stays where it is (the terminal would otherwise
//     move it below the picture, and scroll the whole screen if that is
//     past the last line);
//   - i=<id> when id is positive, so the picture can be replaced: show the
//     next one under another id, then delete this one with KittyDelete,
//     and there is never a moment with neither on screen;
//   - c=<cols>,r=<rows> when both are positive, so the terminal fits the
//     picture into exactly that many cells whatever their size in pixels.
//     Give cols and rows when the cell size isn't known, and the same
//     shape as the picture, since the terminal stretches it to fill them;
//     give 0, 0 to show it pixel for pixel.
//
// The image data stays in the terminal until deleted: see KittyDelete and
// KittyDeleteAll.
func WriteKittyCells(w io.Writer, img image.Image, id, cols, rows int) error {
	return writeKitty(w, img, id, cols, rows, true)
}

// KittyDeleteAll is the Kitty escape that removes every picture on screen
// and frees their data (a=d, d=A), answer suppressed.
const KittyDeleteAll = "\x1b_Ga=d,d=A,q=2\x1b\\"

// KittyDelete returns the Kitty escape that removes the picture with the
// given id and frees its data (a=d, d=I), answer suppressed.
func KittyDelete(id int) string {
	return "\x1b_Ga=d,d=I,i=" + strconv.Itoa(id) + ",q=2\x1b\\"
}

func writeKitty(w io.Writer, img image.Image, id, cellCols, cellRows int, still bool) error {
	if img == nil {
		return errEmptyImage
	}
	b := img.Bounds()
	width, height := b.Dx(), b.Dy()
	if width <= 0 || height <= 0 {
		return errEmptyImage
	}
	bpp := 4
	if isOpaque(img) {
		bpp = 3
	}
	k := &kittyWriter{
		bw:   bufio.NewWriterSize(w, 16<<10),
		left: int64(width) * int64(height) * int64(bpp),
	}
	k.bw.WriteString("\x1b_Ga=T,f=" + strconv.Itoa(8*bpp) +
		",s=" + strconv.Itoa(width) + ",v=" + strconv.Itoa(height) + ",q=2,")
	if still {
		k.bw.WriteString("C=1,")
	}
	if id > 0 {
		k.bw.WriteString("i=" + strconv.Itoa(id) + ",")
	}
	if cellCols > 0 && cellRows > 0 {
		k.bw.WriteString("c=" + strconv.Itoa(cellCols) + ",r=" + strconv.Itoa(cellRows) + ",")
	}

	rows := rgbaRows(img)
	out := make([]byte, bpp*width)
	for y := 0; y < height; y++ {
		row := rows(y)
		if bpp == 3 {
			for x := 0; x < width; x++ {
				copy(out[3*x:3*x+3], row[4*x:4*x+3])
			}
		} else {
			// Our rows are premultiplied; Kitty wants the colour as it
			// was before it was multiplied by alpha.
			for x := 0; x < width; x++ {
				p, o := row[4*x:4*x+4:4*x+4], out[4*x:4*x+4:4*x+4]
				switch a := uint32(p[3]); a {
				case 0xFF, 0:
					copy(o, p)
				default:
					o[0] = uint8(min((uint32(p[0])*255+a/2)/a, 255))
					o[1] = uint8(min((uint32(p[1])*255+a/2)/a, 255))
					o[2] = uint8(min((uint32(p[2])*255+a/2)/a, 255))
					o[3] = p[3]
				}
			}
		}
		if err := k.write(out); err != nil {
			return err
		}
	}
	return k.bw.Flush()
}

// kittyWriter cuts a stream of pixel bytes into Kitty's escapes. The first
// one has been started by the caller, up to its last comma.
type kittyWriter struct {
	bw   *bufio.Writer
	left int64      // bytes still to come, so the last chunk can be marked
	raw  [3072]byte // 3072 bytes are exactly 4096 base64 characters
	n    int        // bytes waiting in raw
	b64  [4096]byte
	more bool // an escape has been written already
}

func (k *kittyWriter) write(p []byte) error {
	for len(p) > 0 {
		c := copy(k.raw[k.n:], p)
		p = p[c:]
		k.n += c
		k.left -= int64(c)
		if k.n < len(k.raw) && k.left > 0 {
			break // wait for a full chunk
		}
		if k.more {
			k.bw.WriteString("\x1b_G")
		}
		k.more = true
		if k.left > 0 {
			k.bw.WriteString("m=1;")
		} else {
			k.bw.WriteString("m=0;")
		}
		base64.StdEncoding.Encode(k.b64[:], k.raw[:k.n])
		k.bw.Write(k.b64[:base64.StdEncoding.EncodedLen(k.n)])
		if _, err := k.bw.WriteString("\x1b\\"); err != nil {
			return err
		}
		k.n = 0
	}
	return nil
}
