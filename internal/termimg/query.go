package termimg

import (
	"errors"
	"time"
)

// What Query sends, in two rounds. Bubble Tea recognises an answer that is
// a CSI sequence, and ignores it should one arrive after Query has given
// up. Two answers are not CSI sequences, the Kitty graphics one (an APC
// string) and the XTVERSION one (a DCS string): a late one would be typed
// into the app as text. So the first round asks only questions answered
// with CSI sequences, and the second asks those two only of a terminal
// that answered the first quickly (see secondRound).
const (
	// firstRound asks for the sizes, then the device attributes.
	firstRound = cellSizeQuery + areaQuery + attributesQuery
)

// secondRound is what Query asks once the first round is answered: the
// Kitty graphics query unless NoKitty; XTVERSION, except behind ConPTY
// when the device attributes answer may have been the ConPTY's own; and,
// for a terminal that lists Sixel, XTSMGRAPHICS (only then: a terminal that
// has never heard of it might misread CSI ... S as "scroll"). When the
// first round was slow, over half the timeout, only XTSMGRAPHICS, whose
// answer is a CSI sequence: over a link that slow the other two answers
// could come after the wait for them is over. "" when there is nothing to
// ask.
func (o QueryOptions) secondRound(r Replies, slow bool) string {
	var q string
	if !slow && !o.NoKitty {
		q += kittyQuery
	}
	// A ConPTY that answers the device attributes query itself never lists
	// Sixel, so one that does came from the terminal, in order.
	if !slow && (!o.ConPTY || r.Sixel) {
		q += versionQuery
	}
	if r.Sixel {
		q += sixelQuery
	}
	if q == "" {
		return ""
	}
	return q + attributesQuery
}

// conPTYGrace is how long Query goes on reading, behind ConPTY, for the
// answers to the size queries that come after the device attributes
// answer (see QueryOptions.Grace).
const conPTYGrace = 250 * time.Millisecond

var (
	errNoAnswer = errors.New("termimg: the terminal didn't answer")
	errTimedOut = errors.New("termimg: timed out")
)

// channel is how Query talks to the terminal on a system: send writes
// queries, and receive waits until deadline for input and returns buf with
// what arrived appended. receive fails with errTimedOut once deadline has
// passed with nothing arrived, or with the error that stopped it.
type channel interface {
	send(queries string) error
	receive(buf []byte, deadline time.Time) ([]byte, error)
}

// converse asks the terminal c its questions, in up to two rounds (see
// firstRound and secondRound), and returns its answers.
func converse(c channel, opts QueryOptions) (Replies, error) {
	var r Replies
	timeout := opts.timeout()
	start := time.Now()
	if !ask(c, firstRound, start.Add(timeout), opts.Grace, &r) {
		return Replies{}, errNoAnswer
	}
	slow := time.Since(start) > timeout/2
	if q := opts.secondRound(r, slow); q != "" {
		// The answers that arrive go into r whether or not this round
		// ends in time: the first round already showed that the terminal
		// answers.
		ask(c, q, time.Now().Add(timeout), 0, &r)
	}
	return r, nil
}

// ask sends queries, which end with the device attributes query, and reads
// the answers into r until that answer is in (true) or deadline passes
// (false).
//
// With grace set, it then goes on reading for up to grace, until an answer
// to CSI 14 t arrives, unless that is in already or the device attributes
// list Sixel. That is for a ConPTY that answers the device attributes query
// itself (Windows' own, and those before Windows Terminal 1.22): it passes
// the size queries on to the terminal, whose answers come after its own,
// in order, the answer to CSI 14 t last.
func ask(c channel, queries string, deadline time.Time, grace time.Duration, r *Replies) bool {
	if err := c.send(queries); err != nil {
		return false
	}
	var got []byte
	var seen answers
	for !seen.attributes {
		var err error
		if got, err = c.receive(got, deadline); err != nil {
			return false
		}
		if len(got) > 64<<10 {
			return false // not answers: something is flooding the input
		}
		seen = parseReplies(got, r)
	}
	if grace <= 0 || r.Sixel || seen.area {
		return true
	}
	end := time.Now().Add(grace)
	if end.After(deadline) {
		end = deadline
	}
	for !seen.area && len(got) <= 64<<10 {
		var err error
		if got, err = c.receive(got, end); err != nil {
			break // the grace is over: the terminal doesn't answer CSI 14 t
		}
		seen = parseReplies(got, r)
	}
	return true
}
