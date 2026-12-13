//go:build !(aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris)

package termimg

import "os"

// TTYCellSize returns the size in pixels of one cell of the terminal f is
// attached to. Here (Windows, and systems without TIOCGWINSZ) there is no
// way to ask: the Windows console API knows nothing of the pixels of the
// terminal behind ConPTY, so ok is always false.
func TTYCellSize(f *os.File) (w, h int, ok bool) {
	return 0, 0, false
}
