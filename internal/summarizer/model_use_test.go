package summarizer

import (
	"context"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/inference"
)

// A summarizer entry that does not allow helper work is never called, and the
// summary says why. The Ollama fallback must not run in its place.
func TestSummarize_EntryNotAllowedForHelperWork(t *testing.T) {
	srv := newOllamaMockServer(t, "should never be asked", nil)
	defer srv.Close()
	cfg := &config.Config{}
	cfg.Session.Summarizer.Enabled = true
	cfg.Session.Summarizer.LLMRef = "coder"
	cfg.Ollama.Enabled, cfg.Ollama.Host, cfg.Ollama.Model = true, srv.URL, "m"
	reg := inference.NewRegistry()
	if err := reg.Add(&inference.LLM{Name: "coder", Kind: inference.KindOpenCode, Model: "m"}); err != nil {
		t.Fatal(err)
	}
	svc := New(cfg, reg)
	short, _, err := svc.SummarizeDual(context.Background(), "session output", "")
	if err != nil || !strings.Contains(short, "model use refused") {
		t.Errorf("dual: short=%q err=%v, want the refusal reason", short, err)
	}
	one, err := svc.Summarize(context.Background(), "session output")
	if err != nil || !strings.Contains(one, "model use refused") {
		t.Errorf("single: %q err=%v, want the refusal reason", one, err)
	}
}
