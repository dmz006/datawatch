package session

import (
	"context"
	"slices"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/llm"
)

type liveDefaultBackend struct {
	name     string
	launched *[]string
	fake     *FakeTmux
}

func (b liveDefaultBackend) Name() string                   { return b.name }
func (b liveDefaultBackend) SupportsInteractiveInput() bool { return true }
func (b liveDefaultBackend) Version() string                { return "" }
func (b liveDefaultBackend) Launch(_ context.Context, _, tmuxSession, _, _ string) error {
	*b.launched = append(*b.launched, b.name)
	_ = b.fake.NewSessionWithSize(tmuxSession, 80, 24)
	return b.fake.PipeOutput(tmuxSession, "/dev/null")
}

// docs/llm-backends.md, "Selecting a backend": switching the default applies at once
// to sessions that name no backend.
func TestSwitchedDefaultBackendLaunchesThatBackend(t *testing.T) {
	mgr, fake := newTestManagerWithFake(t)
	var launched []string
	first := liveDefaultBackend{"live-default-first", &launched, fake}
	second := liveDefaultBackend{"live-default-second", &launched, fake}
	llm.Register(first)
	llm.Register(second)
	mgr.SetLLMBackend(first.Name(), first.Launch)
	mgr.SetLLMBackendObj(first)

	if err := mgr.SwitchDefaultBackend(second.Name()); err != nil {
		t.Fatal(err)
	}

	sess, err := mgr.Start(context.Background(), "echo hi", "", t.TempDir(), nil)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if sess.BackendFamily != second.name || len(launched) != 1 || launched[0] != second.name {
		t.Fatalf("recorded %q, launched %v; want %q for both", sess.BackendFamily, launched, second.name)
	}
}

// cmd/datawatch sets the detection rules from the default backend at start; a
// live switch must leave the rules a restart would.
func TestSwitchedDefaultBackendCarriesItsDetectionRules(t *testing.T) {
	mgr, fake := newTestManagerWithFake(t)
	var launched []string
	for _, name := range []string{"claude-code", "ollama"} {
		if prev, err := llm.Get(name); err == nil {
			t.Cleanup(func() { llm.Register(prev) })
		}
		llm.Register(liveDefaultBackend{name, &launched, fake})
	}
	cfg := config.DefaultConfig()
	cfg.Ollama.Detection.PromptPatterns = []string{"ollama-only> "}
	mgr.SetConfig(cfg)
	mgr.SetDetection(cfg.GetDetection("claude-code"))
	mgr.SetLLMBackend("claude-code", nil)

	for _, name := range []string{"ollama", "claude-code"} {
		if err := mgr.SwitchDefaultBackend(name); err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(mgr.effectivePromptPatterns(), "ollama-only> "); got != (name == "ollama") {
			t.Fatalf("default %s: ollama prompt pattern applied = %v", name, got)
		}
	}
}
