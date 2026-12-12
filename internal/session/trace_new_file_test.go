package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/trace/adapters"
)

// docs/howto/agent-tracing.md: "Every tool call, result and model request is traced, from the backend's own transcript."
func TestTraceIngestReadsAnotherTranscriptFromItsStart(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "trace", "adapters", "testdata", "claude-code.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(strings.TrimRight(string(b), "\n"), "\n")
	cfg, work := t.TempDir(), "/work/own"
	s := Session{FullID: "host-aaaa", TmuxSession: "cs-host-aaaa", ResumeID: "11111111-2222-3333-4444-555555555555",
		BackendFamily: "claude-code", ProjectDir: work, CreatedAt: traceFixedNow, State: StateRunning}
	write := func(id, body string, at time.Time) string {
		p := adapters.ClaudeTranscriptPath(cfg, work, id)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ing, sink, _ := newTestIngestor(t, "summary", DefaultTranscriptLocator(cfg))
	ing.SessionStarted(s)
	write(claudeSessionUUID(s.FullID), strings.Join(lines[:2], ""), traceFixedNow.Add(time.Minute))
	ing.Poll()
	ing.Flush()
	first := len(sink.all())

	second := write(s.ResumeID, strings.Join(lines, "")+"\n", traceFixedNow.Add(2*time.Minute))
	ing.Poll()
	ing.Flush()
	whole, err := adapters.ParseFile(&adapters.ClaudeCode{}, second, &adapters.Context{})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(sink.all()) - first; first == 0 || len(whole) == 0 || got != len(whole) {
		t.Fatalf("first file %d events; the next file holds %d and %d of them were traced", first, len(whole), got)
	}
}
