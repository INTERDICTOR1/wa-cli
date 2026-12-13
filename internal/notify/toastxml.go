package notify

import (
	"encoding/xml"
	"strconv"
	"strings"
)

// toastXML is the Windows toast for a notification. The title and body go
// in as escaped XML text, never inside CDATA, so no text can close an
// element or open one; characters XML can't carry become U+FFFD. Like the
// toasts wa showed before, it is short and silent.
//
// The document stays inside the Basic Multilingual Plane: a character
// beyond it, as most emoji are, goes in as a character reference, which
// the toast's XML parser turns back into the character. The Windows
// Runtime takes a string's length in UTF-16 units, and go-ole (v1.3.0,
// under wintoast) gives it the number of characters instead. Each
// character beyond the plane is two units, so it would cut one unit off
// the end of the document, and Windows would refuse the toast.
func toastXML(title, body string) string {
	var b strings.Builder
	b.WriteString(`<toast activationType="foreground" duration="short"><visual><binding template="ToastGeneric">`)
	for _, text := range []string{title, body} {
		if text == "" {
			continue
		}
		b.WriteString("<text>")
		writeText(&b, text)
		b.WriteString("</text>")
	}
	b.WriteString(`</binding></visual><audio silent="true"/></toast>`)
	return b.String()
}

// writeText writes s to b as XML text: escaped, with each character beyond
// the Basic Multilingual Plane as a character reference (see toastXML).
func writeText(b *strings.Builder, s string) {
	var esc strings.Builder
	_ = xml.EscapeText(&esc, []byte(s)) // a strings.Builder never fails a write
	for _, r := range esc.String() {
		if r > 0xFFFF {
			b.WriteString("&#x")
			b.WriteString(strconv.FormatInt(int64(r), 16))
			b.WriteByte(';')
			continue
		}
		b.WriteRune(r)
	}
}
