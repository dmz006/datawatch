package session

import (
	"context"
	"strings"
	"testing"
)

// The launch with no registered backend runs claude too.
func TestDirectClaudeLaunchHasPromptSuggestionsOff(t *testing.T) {
	mgr, fake := newTestManagerWithFake(t)
	sess, err := mgr.Start(context.Background(), "a made-up task", "", t.TempDir(), &StartOptions{})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(mgr.WaitBackground)
	var launch string
	for _, c := range fake.CallsSnapshot() {
		if c.Session == sess.TmuxSession && len(c.Args) > 0 && strings.Contains(c.Args[0], "--add-dir") {
			launch = c.Args[0]
		}
	}
	if !strings.Contains(launch, " && CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION=false NO_COLOR=1 ") {
		t.Errorf("direct launch line: %q", launch)
	}
}
