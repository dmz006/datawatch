package llm_test

import (
	"context"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/llm"
	"github.com/dmz006/datawatch/internal/llm/typedtest"
)

func TestSendKeysRefusesControlKeys(t *testing.T) {
	typed := typedtest.Capture(t)
	for _, bad := range []string{"\x03", "\x04", "\t", "\x15", "\x1b", "\x7f", "\x00"} {
		err := llm.SendKeys(context.Background(), "cs-typed", "echo 'a"+bad+"b'")
		if err == nil || !strings.Contains(err.Error(), "control character") {
			t.Errorf("byte %q: err = %v, want a control character refusal", bad, err)
		}
	}
	if n := len(typed()); n != 0 {
		t.Errorf("%d refused lines still reached tmux", n)
	}
	if err := llm.SendKeys(context.Background(), "cs-typed", "echo 'it''s\r\nfine é'"); err != nil {
		t.Errorf("line breaks and non-ASCII must pass: %v", err)
	}
}
