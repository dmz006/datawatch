package llm

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPaneLinesKeepsEveryTypedLineShort(t *testing.T) {
	for _, text := range []string{
		strings.Repeat("'", 5000),
		strings.Repeat("é日🎉", 2000),
		"short\n" + strings.Repeat("x", 3000) + "\n\nlast",
		"short",
		"",
	} {
		got := PaneLines(text)
		for _, line := range strings.Split(got, "\n") {
			// quoting grows an apostrophe to four bytes; the typed command adds a short prefix
			if n := len(ShellQuote(line)); n >= 4000 {
				t.Errorf("quoted line of %d bytes", n)
			}
			if !utf8.ValidString(line) {
				t.Error("a character was cut in two")
			}
		}
		if strings.ReplaceAll(got, "\n", "") != strings.ReplaceAll(PrintableText(text), "\n", "") {
			t.Error("text was lost or changed")
		}
	}
	if got := PaneLines("one\ntwo"); got != "one\ntwo" {
		t.Errorf("short lines changed: %q", got)
	}
}
