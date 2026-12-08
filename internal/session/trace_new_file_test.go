package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// docs/howto/agent-tracing.md: every tool call of the backend's own transcript is traced,
// also when that transcript continues in another file.
func TestTraceIngestReadsAnotherTranscriptFromItsStart(t *testing.T) {
	lines := piFixtureLines(t)
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first.jsonl"), filepath.Join(dir, "second.jsonl")
	if err := os.WriteFile(first, []byte(strings.Join(lines[:2], "")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte(strings.Join(lines, "")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	count := func(paths ...string) int {
		current := paths[0]
		ing, sink, _ := newTestIngestor(t, "summary", func(Session) string { return current })
		ing.SessionStarted(piSession())
		for _, p := range paths {
			current = p
			ing.Poll()
			ing.Flush()
		}
		return len(sink.all())
	}

	alone, other, both := count(first), count(second), count(first, second)
	if alone == 0 || other == 0 || both != alone+other {
		t.Fatalf("first file %d events, second %d, one after the other %d; want the sum", alone, other, both)
	}
}
