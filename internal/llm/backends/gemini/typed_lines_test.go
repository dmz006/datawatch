package gemini

import (
	"testing"

	"github.com/dmz006/datawatch/internal/llm/typedtest"
)

func TestTypedPrintedLinesHaveNoControlKeys(t *testing.T) {
	typed := typedtest.Capture(t)
	printLines("cs-typed", "a\x03b\n\tc\x15\x7f's")
	for _, line := range typed() {
		typedtest.NoControlKeys(t, line)
	}
}

func TestTypedTaskNoteHasNoControlKeys(t *testing.T) {
	line := taskNoteLine("a\x03b\x15's")
	typedtest.NoControlKeys(t, line)
	if got := typedtest.Run(t, t.TempDir(), line); got != "[gemini] a b 's\n" {
		t.Errorf("pane shows %q", got)
	}
}
