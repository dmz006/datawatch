package llm

import "strings"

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

func isControlKey(r rune) bool {
	return (r < 0x20 && r != '\n' && r != '\r') || r == 0x7f
}
