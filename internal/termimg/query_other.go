//go:build !(aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris || windows)

package termimg

import (
	"errors"
	"os"
)

// Query asks the terminal what it can draw. On this system it can't.
func Query(in, out *os.File, opts QueryOptions) (Replies, error) {
	return Replies{}, errors.New("termimg: querying the terminal isn't supported here")
}
