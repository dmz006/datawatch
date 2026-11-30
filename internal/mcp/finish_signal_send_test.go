package mcp

import (
	"strings"
	"testing"
)

// The writer of a discussion entry is told which subscribers will not get it.
func TestDiscussionWriteAnswerNamesWhoWillNotGetThePush(t *testing.T) {
	got := string(withNotDelivered([]byte(`{"ok":true,"id":7}`), []string{"worker: not delivered: finished"}))
	for _, want := range []string{`"not_delivered":["worker: not delivered: finished"]`, `"ok":true`, `"id":7`} {
		if !strings.Contains(got, want) {
			t.Errorf("answer %s lacks %s", got, want)
		}
	}
	if got := string(withNotDelivered([]byte(`{"ok":true}`), nil)); got != `{"ok":true}` {
		t.Errorf("nobody refused, yet the answer changed: %s", got)
	}
}
