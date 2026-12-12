package session

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/trace/adapters"
)

// docs/howto/agent-tracing.md: a session's trace comes from the backend's own transcript.
// Hand-written transcripts stand for Claude Code's; the real run is named in docs/testing.md.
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

// Same source: of a session's own transcripts the newest is read, and none from before the session.
func TestTranscriptLocatorTakesTheNewestOwnFileSinceCreation(t *testing.T) {
	cfg, work := t.TempDir(), "/work/shared"
	const resumed = "11111111-2222-4333-8444-555555555555"
	own := adapters.ClaudeTranscriptPath(cfg, work, claudeSessionUUID("host-aaaa"))
	prior := adapters.ClaudeTranscriptPath(cfg, work, resumed)
	if err := os.MkdirAll(filepath.Dir(own), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{own, prior} {
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stamp := func(p string, after time.Duration) {
		if err := os.Chtimes(p, traceFixedNow.Add(after), traceFixedNow.Add(after)); err != nil {
			t.Fatal(err)
		}
	}
	loc := DefaultTranscriptLocator(cfg)
	s := Session{FullID: "host-aaaa", ResumeID: resumed, TmuxSession: "cs-host-aaaa",
		BackendFamily: "claude-code", ProjectDir: work, CreatedAt: traceFixedNow}
	for _, newer := range []string{own, prior} {
		stamp(own, time.Minute)
		stamp(prior, time.Minute)
		stamp(newer, 2*time.Minute)
		if got := loc(s); got != newer {
			t.Errorf("locator = %q, want the newest own file %q", got, newer)
		}
	}
	stamp(own, -time.Hour)
	stamp(prior, -2*time.Hour)
	if got := loc(s); got != "" {
		t.Errorf("only files from before the session: locator = %q, want none", got)
	}
}
