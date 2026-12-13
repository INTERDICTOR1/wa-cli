package termimg

import (
	"os"
	"testing"
)

func TestCellFromWinsize(t *testing.T) {
	tests := []struct {
		cols, rows, xpix, ypix int
		w, h                   int
		ok                     bool
	}{
		{120, 30, 1200, 600, 10, 20, true},
		{80, 24, 720, 432, 9, 18, true},
		{211, 54, 1920, 1040, 9, 19, true},    // rounds down
		{100, 40, 3600, 3040, 36, 76, true},   // big font on a 4K screen
		{80, 24, 0, 0, 0, 0, false},           // the terminal doesn't say
		{0, 0, 800, 600, 0, 0, false},         // no cells
		{80, 24, 80, 24, 0, 0, false},         // one pixel per cell: nonsense
		{80, 24, 800, 240, 10, 10, true},      // square cells: unusual, but they exist
		{80, 24, 800, 24 * 50, 0, 0, false},   // five times as tall as wide
		{10, 10, 100000, 200000, 0, 0, false}, // absurd
		{-1, 24, 800, 480, 0, 0, false},
	}
	for _, tt := range tests {
		w, h, ok := cellFromWinsize(tt.cols, tt.rows, tt.xpix, tt.ypix)
		if w != tt.w || h != tt.h || ok != tt.ok {
			t.Errorf("cellFromWinsize(%d, %d, %d, %d) = %d, %d, %v; want %d, %d, %v",
				tt.cols, tt.rows, tt.xpix, tt.ypix, w, h, ok, tt.w, tt.h, tt.ok)
		}
	}
}

func TestTTYCellSizeNotATerminal(t *testing.T) {
	if _, _, ok := TTYCellSize(nil); ok {
		t.Error("TTYCellSize(nil) reported a size")
	}
	f, err := os.CreateTemp(t.TempDir(), "notatty")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, _, ok := TTYCellSize(f); ok {
		t.Error("TTYCellSize of a plain file reported a size")
	}
}
