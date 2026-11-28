package llm

import (
	"strings"
	"unicode/utf8"
)

// ShellQuote quotes s as one word for a POSIX shell.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// HasControlKeys reports whether s holds a byte that a pane acts on as a key
// press when the text is typed, which no shell quoting changes. Line breaks do
// not count: typed inside quotes they stay part of the text.
func HasControlKeys(s string) bool {
	return strings.IndexFunc(s, isControlKey) >= 0
}

// PrintableText is s made safe to type for display: line breaks are kept and
// every other control character becomes a space. Use it only where the pane
// shows the text; a program that must receive the text exactly gets it another
// way.
func PrintableText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\r' || isControlKey(r) {
			return ' '
		}
		return r
	}, strings.ReplaceAll(s, "\r\n", "\n"))
}

// paneLineMax bounds one line of displayed text. A terminal drops what passes
// 4095 bytes of a typed line while the shell is busy, and quoting grows a byte
// to at most four.
const paneLineMax = 900

// PaneLines is PrintableText with long lines broken, between characters, so
// that no line typed to show it reaches the terminal's line limit. Nothing is
// left out.
func PaneLines(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range PrintableText(s) {
		w := utf8.RuneLen(r)
		if w < 0 {
			w = utf8.RuneLen(utf8.RuneError)
		}
		if r != '\n' && n+w > paneLineMax {
			b.WriteByte('\n')
			n = 0
		}
		b.WriteRune(r)
		if r == '\n' {
			n = 0
		} else {
			n += w
		}
	}
	return b.String()
}

func isControlKey(r rune) bool {
	return (r < 0x20 && r != '\n' && r != '\r') || r == 0x7f
}
