package session

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/trace/adapters"
)

// docs/howto/agent-tracing.md: a session's trace comes from the backend's own transcript.
func TestTranscriptLocatorTakesTheSessionsOwnTranscript(t *testing.T) {
	cfg, work := t.TempDir(), "/work/shared"
	write := func(fullID string, at time.Time) string {
		p := adapters.ClaudeTranscriptPath(cfg, work, claudeSessionUUID(fullID))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	sess := func(fullID string) Session {
		return Session{FullID: fullID, TmuxSession: "cs-" + fullID, BackendFamily: "claude-code",
			ProjectDir: work, CreatedAt: traceFixedNow}
	}
	own := write("host-aaaa", traceFixedNow.Add(time.Minute))
	other := write("host-bbbb", traceFixedNow.Add(2*time.Minute))

	loc := DefaultTranscriptLocator(cfg)
	if got := loc(sess("host-aaaa")); got != own {
		t.Errorf("session aaaa locator = %q, want its own %q", got, own)
	}
	if got := loc(sess("host-bbbb")); got != other {
		t.Errorf("session bbbb locator = %q, want its own %q", got, other)
	}
	if got := loc(sess("host-cccc")); got != "" {
		t.Errorf("session with no transcript of its own got %q", got)
	}
	byRef := sess("host-aaaa")
	byRef.BackendFamily, byRef.LLMRef = "", "claude-code"
	if got := loc(byRef); got != own {
		t.Errorf("session named by its LLM reference: locator = %q, want %q", got, own)
	}
}
