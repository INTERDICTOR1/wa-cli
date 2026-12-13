package notify

import (
	"encoding/xml"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

// hostile are texts a sender controls (a message, a push name, a group
// subject) that break a toast built by pasting text into XML or a script.
var hostile = []string{
	"]]><text>$(Start-Process calc)</text><![CDATA[",
	"\"@\n$(Start-Process calc)\n@\"",
	"`$(calc)` ${env:USERNAME} $env:TEMP '@ \"@",
	"<script>alert(1)</script> & &amp; &#x41; &lt; ]]>",
	"bell\x07 escape\x1b[31m nul\x00 del\x7f c1\u0085\u009b",
	"invalid \xff\xfe utf-8 and an encoded surrogate \xed\xa0\x80",
	"noncharacters ￾ ￿",
	"line1\r\nline2\rline3 line4 line5\ttab",
	"emoji 👨‍👩‍👧 🇮🇳 é and RTL שלום",
	"   ",
	"",
}

// toast is the part of a toast's XML the tests look at.
type toast struct {
	XMLName        xml.Name `xml:"toast"`
	ActivationType string   `xml:"activationType,attr"`
	Duration       string   `xml:"duration,attr"`
	Binding        struct {
		Template string   `xml:"template,attr"`
		Texts    []string `xml:"text"`
	} `xml:"visual>binding"`
	Audio struct {
		Silent string `xml:"silent,attr"`
	} `xml:"audio"`
}

// xmlSafe is s with the characters XML can't carry replaced by U+FFFD, as
// xml.EscapeText does.
func xmlSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if r == 0x09 || r == 0x0A || r == 0x0D ||
			r >= 0x20 && r <= 0xD7FF || r >= 0xE000 && r <= 0xFFFD || r >= 0x10000 && r <= 0x10FFFF {
			return r
		}
		return '�'
	}, s)
}

func TestToastXMLKeepsHostileTextAsText(t *testing.T) {
	for _, title := range hostile {
		for _, body := range hostile {
			title, body := clean(title, maxTitle, false), clean(body, maxBody, true)
			doc := toastXML(title, body)
			if strings.Contains(doc, "<![CDATA[") {
				t.Fatalf("toastXML(%q, %q) uses CDATA: %s", title, body, doc)
			}
			for _, r := range doc {
				if r > 0xFFFF {
					t.Fatalf("toastXML(%q, %q) has %U, beyond the Basic Multilingual Plane: %s", title, body, r, doc)
				}
			}
			var got toast
			if err := xml.Unmarshal([]byte(doc), &got); err != nil {
				t.Fatalf("toastXML(%q, %q) is not well-formed XML: %v\n%s", title, body, err, doc)
			}
			var want []string
			for _, text := range []string{title, body} {
				if text != "" {
					want = append(want, xmlSafe(text))
				}
			}
			if !slices.Equal(got.Binding.Texts, want) {
				t.Errorf("toastXML(%q, %q) texts = %q, want %q\n%s", title, body, got.Binding.Texts, want, doc)
			}
			if got.ActivationType != "foreground" || got.Duration != "short" ||
				got.Binding.Template != "ToastGeneric" || got.Audio.Silent != "true" {
				t.Errorf("toastXML(%q, %q) = %+v, want a short, silent ToastGeneric toast", title, body, got)
			}
		}
	}
}

// TestToastXMLSurvivesGoOLE reads the toast as Windows gets it: go-ole
// (v1.3.0, NewHString) encodes the document as UTF-16 but gives its length
// as the number of characters, so Windows reads that many UTF-16 units.
// Most emoji are two units each.
func TestToastXMLSurvivesGoOLE(t *testing.T) {
	for _, text := range []string{"see you tomorrow 🙂", "📷 Photo", "Family 👨‍👩‍👧", "𠜎 & <b>", "🇮🇳 x"} {
		doc := toastXML(text, text)
		units := utf16.Encode([]rune(doc))
		seen := string(utf16.Decode(units[:min(len(units), utf8.RuneCountInString(doc))]))
		var got toast
		if err := xml.Unmarshal([]byte(seen), &got); err != nil {
			t.Fatalf("toastXML(%q) as Windows reads it is not well-formed XML: %v\n%s", text, err, seen)
		}
		if want := []string{text, text}; !slices.Equal(got.Binding.Texts, want) {
			t.Errorf("toastXML(%q) as Windows reads it has texts %q, want %q", text, got.Binding.Texts, want)
		}
	}
}

func TestSendCleansBeforeShowing(t *testing.T) {
	var gotTitle, gotBody string
	saved := send
	t.Cleanup(func() { send = saved })
	send = func(title, body string) error {
		gotTitle, gotBody = title, body
		return nil
	}

	if err := Send(" Eve\r\n\x1b[2J ", "hi\r\nthere\x00\x07"); err != nil {
		t.Fatal(err)
	}
	if gotTitle != "Eve [2J" || gotBody != "hi\nthere" {
		t.Errorf("Send passed on %q, %q; want %q, %q", gotTitle, gotBody, "Eve [2J", "hi\nthere")
	}

	if err := Send(strings.Repeat("t", 1000), strings.Repeat("b", 5000)); err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(gotTitle); n != maxTitle {
		t.Errorf("long title passed on with %d runes, want %d", n, maxTitle)
	}
	if n := utf8.RuneCountInString(gotBody); n != maxBody {
		t.Errorf("long body passed on with %d runes, want %d", n, maxBody)
	}
}

func TestClean(t *testing.T) {
	tests := []struct {
		in, title, body string
	}{
		{"plain", "plain", "plain"},
		{"  padded \n", "padded", "padded"},
		{"a\tb", "a b", "a b"},
		{"one\ntwo\r\nthree\rfour", "one two three four", "one\ntwo\nthree\nfour"},
		{"para line end", "para line end", "para\nline\nend"},
		{"nul\x00bell\x07esc\x1bdel\x7fc1\u0085\u009bend", "nulbellescdelc1end", "nulbellescdelc1end"},
		{"bad \xff utf-8", "bad � utf-8", "bad � utf-8"},
		{"\x1b\x00", "", ""},
		{"👨‍👩‍👧 é שלום", "👨‍👩‍👧 é שלום", "👨‍👩‍👧 é שלום"},
	}
	for _, tt := range tests {
		if got := clean(tt.in, 100, false); got != tt.title {
			t.Errorf("clean(%q) as a title = %q, want %q", tt.in, got, tt.title)
		}
		if got := clean(tt.in, 100, true); got != tt.body {
			t.Errorf("clean(%q) as a body = %q, want %q", tt.in, got, tt.body)
		}
	}
}

func TestTruncate(t *testing.T) {
	family := "👨‍👩‍👧" // five runes, one grapheme cluster
	tests := []struct {
		in    string
		limit int
		want  string
	}{
		{"abc", 5, "abc"},
		{"abcde", 5, "abcde"},
		{"abcdef", 5, "abcd…"},
		{"abc def", 5, "abc…"},
		{"ab" + family + "cd", 6, "ab…"},
		{"ab" + family + "cd", 8, "ab" + family + "…"},
		{"ééé", 4, "é…"},
		{"🇮🇳🇮🇳🇮🇳", 4, "🇮🇳…"},
	}
	for _, tt := range tests {
		got := truncate(tt.in, tt.limit)
		if got != tt.want {
			t.Errorf("truncate(%q, %d) = %q, want %q", tt.in, tt.limit, got, tt.want)
		}
		if n := utf8.RuneCountInString(got); n > tt.limit {
			t.Errorf("truncate(%q, %d) has %d runes", tt.in, tt.limit, n)
		}
	}
}

// TestWindowsBuildNeverUsesPowerShell guards the fix for a remote code
// execution: on Windows, beeep and go-toast's toast package show a toast
// through a PowerShell script built from the message text when the COM
// route fails. The Windows build must use wintoast directly, without its
// PowerShell options.
func TestWindowsBuildNeverUsesPowerShell(t *testing.T) {
	ctx := build.Default
	ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = "windows", "amd64", false
	pkg, err := ctx.ImportDir(".", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(pkg.GoFiles, "notify_windows.go") {
		t.Fatalf("the Windows build doesn't include notify_windows.go: %v", pkg.GoFiles)
	}
	for _, path := range []string{"github.com/gen2brain/beeep", "git.sr.ht/~jackmordaunt/go-toast"} {
		if slices.Contains(pkg.Imports, path) {
			t.Errorf("the Windows build imports %s, whose toasts fall back to PowerShell", path)
		}
	}
	if !slices.Contains(pkg.Imports, "git.sr.ht/~jackmordaunt/go-toast/wintoast") {
		t.Errorf("the Windows build doesn't import wintoast: %v", pkg.Imports)
	}
	fset := token.NewFileSet()
	for _, name := range pkg.GoFiles {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && strings.Contains(strings.ToLower(id.Name), "powershell") {
				t.Errorf("%s uses %s", fset.Position(id.Pos()), id.Name)
			}
			return true
		})
	}
}
