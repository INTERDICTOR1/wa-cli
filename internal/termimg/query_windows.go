//go:build windows

package termimg

import (
	"errors"
	"fmt"
	"os"
	"time"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Query asks the terminal that in and out are attached to what it can draw
// and how big its cells are (see Replies). It must run before anything else
// reads the console (internal/conin, Bubble Tea).
//
// Windows Terminal (1.22 and later) and VS Code answer through ConPTY,
// which puts each answer into the console's input as key presses carrying
// its characters; they are read here from what is waiting, never blocking.
// The classic console window answers the device attributes query itself,
// without Sixel, and so does the ConPTY built into Windows 10 and 11
// (Windows Terminal before 1.22), which can't pass pictures on anyway.
//
// The Kitty query is never sent: ConPTY loses its answer and types its last
// character as an Alt+\ key press. A ConPTY that answers the device
// attributes query itself passes the others on, so the terminal's answers
// come after it: see QueryOptions.ConPTY and Grace. Afterwards, grace
// period included, the console's input is emptied, so that no late answer
// can reach the app as typing.
func Query(in, out *os.File, opts QueryOptions) (Replies, error) {
	var r Replies
	if in == nil || out == nil {
		return r, errNotTerminal
	}
	hIn, hOut := windows.Handle(in.Fd()), windows.Handle(out.Fd())
	var inMode, outMode uint32
	if windows.GetConsoleMode(hIn, &inMode) != nil || windows.GetConsoleMode(hOut, &outMode) != nil {
		return r, errNotTerminal // a pipe or a file (mintty, redirection)
	}
	// Escape sequences are only acted on with virtual terminal processing
	// on; a console too old for it would print the queries.
	if err := windows.SetConsoleMode(hOut, outMode|windows.ENABLE_PROCESSED_OUTPUT|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING); err != nil {
		return r, fmt.Errorf("termimg: the console doesn't take escape sequences: %w", err)
	}
	defer windows.SetConsoleMode(hOut, outMode) //nolint:errcheck // nothing better to do if it fails
	// No line editing, echo or Ctrl+C handling while the answers come in.
	if err := windows.SetConsoleMode(hIn, windows.ENABLE_VIRTUAL_TERMINAL_INPUT); err != nil {
		return r, err
	}
	defer windows.SetConsoleMode(hIn, inMode)  //nolint:errcheck // as above
	_ = windows.FlushConsoleInputBuffer(hIn)   // keys pressed before now
	defer windows.FlushConsoleInputBuffer(hIn) //nolint:errcheck // answers too late to be read

	opts.NoKitty, opts.ConPTY = true, true
	return converse(&consoleChannel{hIn: hIn, out: out, recs: make([]inputRecord, 256)}, opts)
}

var errNotTerminal = errors.New("termimg: not a console")

// consoleChannel is a console's input and output: the channel Query uses
// on Windows. The answers arrive as key presses carrying their characters.
type consoleChannel struct {
	hIn  windows.Handle
	out  *os.File
	recs []inputRecord
}

func (c *consoleChannel) send(queries string) error {
	_, err := c.out.WriteString(queries)
	return err
}

func (c *consoleChannel) receive(got []byte, deadline time.Time) ([]byte, error) {
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return got, errTimedOut
		}
		ev, err := windows.WaitForSingleObject(c.hIn, uint32(left.Milliseconds())+1)
		if err != nil {
			return got, err // the console is gone
		}
		if ev != windows.WAIT_OBJECT_0 {
			return got, errTimedOut
		}
		var n uint32
		if err := windows.GetNumberOfConsoleInputEvents(c.hIn, &n); err != nil {
			return got, err
		}
		if n == 0 {
			time.Sleep(time.Millisecond) // signalled with nothing to read
			continue
		}
		k, err := readConsoleInput(c.hIn, c.recs[:min(int(n), len(c.recs))])
		if err != nil {
			return got, err
		}
		for _, rec := range c.recs[:k] {
			got = rec.appendChars(got)
		}
		return got, nil
	}
}

// inputRecord is the Win32 INPUT_RECORD: an event type, then the event.
type inputRecord struct {
	eventType uint16
	_         uint16
	event     [16]byte
}

const keyEvent = 0x0001

// appendChars appends the characters a key-down event carries to b; other
// events carry none. The answers are plain ASCII; a character outside the
// Basic Multilingual Plane (two events) is dropped.
func (rec *inputRecord) appendChars(b []byte) []byte {
	if rec.eventType != keyEvent {
		return b
	}
	e := rec.event[:]
	down := e[0] != 0 || e[1] != 0 || e[2] != 0 || e[3] != 0
	repeat := int(e[4]) | int(e[5])<<8
	char := rune(int(e[10]) | int(e[11])<<8)
	if !down || char == 0 || (char >= 0xD800 && char < 0xE000) {
		return b
	}
	for i := 0; i < min(max(repeat, 1), 64); i++ {
		b = utf8.AppendRune(b, char)
	}
	return b
}

// golang.org/x/sys/windows does not wrap ReadConsoleInputW.
var procReadConsoleInputW = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReadConsoleInputW")

// readConsoleInput reads up to len(buf) waiting records. It blocks while
// none are waiting, so it is only called once some are.
func readConsoleInput(h windows.Handle, buf []inputRecord) (int, error) {
	var n uint32
	ok, _, err := procReadConsoleInputW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&n)))
	if ok == 0 {
		return 0, fmt.Errorf("ReadConsoleInput: %w", err)
	}
	return int(n), nil
}
