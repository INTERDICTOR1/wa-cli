package termimg

// cellFromWinsize works out the size of one cell in pixels from a window
// size as the kernel reports it (TIOCGWINSZ): cols x rows cells covering
// xpix x ypix pixels. ok is false unless every number is there and the
// result looks like a real character cell: many terminals leave the pixel
// fields at 0, and a few put nonsense there.
//
// The division rounds down. Some terminals count their padding in the
// pixel size, which makes a cell look a fraction bigger than it is; rounding
// down keeps a picture sized from it inside the screen.
func cellFromWinsize(cols, rows, xpix, ypix int) (w, h int, ok bool) {
	if cols <= 0 || rows <= 0 || xpix <= 0 || ypix <= 0 {
		return 0, 0, false
	}
	w, h = xpix/cols, ypix/rows
	// From a tiny bitmap font to a large font on a 4K screen, and between
	// square and four times as tall as wide.
	if w < 2 || h < 4 || w > 256 || h > 512 || h < w || h > 4*w {
		return 0, 0, false
	}
	return w, h, true
}
