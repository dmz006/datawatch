package claudecode

import (
	"testing"

	"github.com/dmz006/datawatch/internal/llm/typedtest"
)

func TestTypedSessionNameHasNoControlKeys(t *testing.T) {
	b := &Backend{}
	b.SetSessionName("a\x03b\tc's")
	typedtest.NoControlKeys(t, b.postFlagsStr())
}
