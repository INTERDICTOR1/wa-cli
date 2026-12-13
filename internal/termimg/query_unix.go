//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package termimg

import (
	"errors"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// Query asks the terminal that in and out are attached to what it can draw
// and how big its cells are (see Replies). It must run before anything
// else reads the terminal, Bubble Tea included: it switches the terminal to
// raw mode while it waits, and puts it back as it was before returning.
//
// Each round of queries ends with the device attributes query. Every
// terminal answers it, and answers in order, so once its answer is in
// nothing else is coming (behind ConPTY, see QueryOptions). Before
// returning, Query throws away whatever input is left unread, so that a
// straggling answer is neither echoed nor read by the program as typing. A
// terminal that doesn't answer in time gives empty Replies and an error.
func Query(in, out *os.File, opts QueryOptions) (Replies, error) {
	if in == nil || out == nil {
		return Replies{}, errNotTerminal
	}
	fd := int(in.Fd())
	if !term.IsTerminal(fd) || !term.IsTerminal(int(out.Fd())) {
		return Replies{}, errNotTerminal
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return Replies{}, err
	}
	defer term.Restore(fd, state) //nolint:errcheck // nothing better to do if it fails
	defer discardInput(fd)

	return converse(&ttyChannel{fd: fd, out: out, buf: make([]byte, 4096)}, opts)
}

var errNotTerminal = errors.New("termimg: not a terminal")

// ttyChannel is a terminal's file descriptor: the channel Query uses on
// Unix.
type ttyChannel struct {
	fd  int
	out *os.File
	buf []byte
}

func (c *ttyChannel) send(queries string) error {
	_, err := c.out.WriteString(queries)
	return err
}

func (c *ttyChannel) receive(got []byte, deadline time.Time) ([]byte, error) {
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return got, errTimedOut
		}
		// select, not poll: on macOS poll doesn't work on terminals.
		var fds unix.FdSet
		fds.Set(c.fd)
		tv := unix.NsecToTimeval(left.Nanoseconds())
		n, err := unix.Select(c.fd+1, &fds, nil, nil, &tv)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return got, err
		}
		if n <= 0 {
			return got, errTimedOut
		}
		k, err := unix.Read(c.fd, c.buf)
		if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
			continue
		}
		if err != nil {
			return got, err
		}
		if k <= 0 {
			return got, io.EOF
		}
		return append(got, c.buf[:k]...), nil
	}
}

// discardInput reads and throws away the input waiting on fd, which is in
// raw mode, so that everything that has arrived can be read. This is
// tcflush(TCIFLUSH) done by reading, which works the same on every Unix.
// It gives up after a megabyte: something is flooding the input.
func discardInput(fd int) {
	buf := make([]byte, 4096)
	for total := 0; total < 1<<20; {
		var fds unix.FdSet
		fds.Set(fd)
		var tv unix.Timeval // zero: don't wait
		n, err := unix.Select(fd+1, &fds, nil, nil, &tv)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || n <= 0 {
			return
		}
		k, err := unix.Read(fd, buf)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || k <= 0 {
			return
		}
		total += k
	}
}
