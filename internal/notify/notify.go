// Package notify sends OS desktop notifications for incoming WhatsApp
// messages.
//
// The title and body come from other people: a contact's push name, a
// group's subject, the text of a message. Send treats them as hostile: it
// drops control characters and caps their length, and on Windows the
// toast's XML is built here with the text escaped (see push in
// notify_windows.go).
package notify

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// The longest title and body Send passes on, in characters (runes).
// Longer text is cut between two characters as people see them and ends
// with "…". Popups show a few lines at most, so nothing visible is lost.
const (
	maxTitle = 256
	maxBody  = 1024
)

// Send shows a desktop notification with the given title and body.
// Desktop notification support varies a lot by OS/environment (e.g. a
// minimal Linux setup without notify-send installed) — callers should
// log a failure here, not treat it as fatal, since a missed popup
// shouldn't take down message receiving.
func Send(title, body string) error {
	return send(clean(title, maxTitle, false), clean(body, maxBody, true))
}

// send shows a cleaned popup in the platform's way (push); tests replace
// it.
var send = push

// clean makes s fit to show in a popup. Invalid UTF-8 becomes U+FFFD and
// control characters are dropped. Line breaks are kept in a body
// (multiline) and become spaces in a title, as tabs do in both. The result
// is cut to at most limit runes, without splitting an emoji or an accented
// letter.
func clean(s string, limit int, multiline bool) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029':
			if multiline {
				b.WriteByte('\n')
			} else {
				b.WriteByte(' ')
			}
		case r == '\t':
			b.WriteByte(' ')
		case unicode.IsControl(r):
			// C0, DEL and C1: nothing to show, and some popups
			// draw them as boxes or refuse the text.
		default:
			b.WriteRune(r)
		}
	}
	return truncate(strings.TrimSpace(b.String()), limit)
}

// truncate cuts s to at most limit runes, ending with "…" when it cuts. It
// cuts between grapheme clusters, so a flag, a family emoji or a letter
// with its accents stays whole or goes whole.
func truncate(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	var b strings.Builder
	n, state := 0, -1
	for s != "" {
		var cluster string
		cluster, s, _, state = uniseg.FirstGraphemeClusterInString(s, state)
		c := utf8.RuneCountInString(cluster)
		if n+c > limit-1 { // leave room for "…"
			break
		}
		b.WriteString(cluster)
		n += c
	}
	return strings.TrimRightFunc(b.String(), unicode.IsSpace) + "…"
}
