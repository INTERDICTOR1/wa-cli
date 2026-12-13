//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package termimg

import (
	"os"

	"golang.org/x/sys/unix"
)

// TTYCellSize returns the size in pixels of one cell of the terminal that f
// (usually standard output) is attached to, as the terminal reports it to
// the kernel. ok is false when f isn't a terminal or the terminal doesn't
// report pixels. It asks the kernel, not the terminal, so it is cheap, can
// be called at any time and never disturbs the input, and it follows font
// size changes. Kitty, Ghostty, WezTerm, iTerm2, foot, xterm, Alacritty,
// Konsole and VTE-based terminals fill it in; VS Code doesn't.
//
// Over ssh the size is the one the ssh client sent. Windows' own (Win32
// OpenSSH) always sends 640x480 pixels, whatever the window's size, so
// that size counts as none.
func TTYCellSize(f *os.File) (w, h int, ok bool) {
	if f == nil {
		return 0, 0, false
	}
	rc, err := f.SyscallConn() // unlike Fd, leaves the file's blocking mode alone
	if err != nil {
		return 0, 0, false
	}
	var ws *unix.Winsize
	var ioErr error
	if err := rc.Control(func(fd uintptr) {
		ws, ioErr = unix.IoctlGetWinsize(int(fd), unix.TIOCGWINSZ)
	}); err != nil || ioErr != nil || ws == nil {
		return 0, 0, false
	}
	if ws.Xpixel == 640 && ws.Ypixel == 480 {
		return 0, 0, false
	}
	return cellFromWinsize(int(ws.Col), int(ws.Row), int(ws.Xpixel), int(ws.Ypixel))
}
