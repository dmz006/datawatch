package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/llm"
	"github.com/dmz006/datawatch/internal/session"
)

type savedDefaultBackend struct{ name string }

func (b savedDefaultBackend) Name() string                   { return b.name }
func (b savedDefaultBackend) SupportsInteractiveInput() bool { return true }
func (b savedDefaultBackend) Version() string                { return "" }
func (b savedDefaultBackend) Launch(context.Context, string, string, string, string) error {
	return nil
}

// docs/datawatch-definitions.md, "Default LLM backend": the backend used when a
// session names none, from the moment it is saved.
func TestSavedDefaultBackendAppliesWithoutRestart(t *testing.T) {
	first, second := savedDefaultBackend{"saved-default-first"}, savedDefaultBackend{"saved-default-second"}
	llm.Register(first)
	llm.Register(second)
	mgr, err := session.NewManager("testhost", t.TempDir(), "/bin/echo", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.SetLLMBackend(first.name, first.Launch)
	mgr.SetLLMBackendObj(first)
	s := &Server{cfg: config.DefaultConfig(), cfgPath: filepath.Join(t.TempDir(), "config.yaml"),
		manager: mgr, availableBackends: []string{first.name, second.name}}

	if code, body := putConfigRaw(t, s, map[string]interface{}{"session.llm_backend": second.name}); code != http.StatusOK {
		t.Fatalf("PUT: %d %q", code, body)
	}
	if got := mgr.ActiveBackend(); got != second.name {
		t.Fatalf("active backend = %q after saving %q", got, second.name)
	}
}

type probeBackend struct {
	name     string
	launched *[]string
	fake     *session.FakeTmux
}

func (b probeBackend) Name() string                   { return b.name }
func (b probeBackend) SupportsInteractiveInput() bool { return true }
func (b probeBackend) Version() string                { return "" }
func (b probeBackend) Launch(_ context.Context, _, tmuxSession, _, _ string) error {
	*b.launched = append(*b.launched, b.name)
	_ = b.fake.NewSessionWithSize(tmuxSession, 80, 24)
	return b.fake.PipeOutput(tmuxSession, "/dev/null")
}

// docs/llm-backends.md, "Selecting a Backend": a value saved with POST /api/backends/active is used at once.
func TestBackendsActiveRouteLaunchesSwitchedBackend(t *testing.T) {
	mgr, err := session.NewManager("testhost", t.TempDir(), "/bin/echo", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	fake := mgr.WithFakeTmux()
	var launched []string
	first, second := probeBackend{"probe-first", &launched, fake}, probeBackend{"probe-second", &launched, fake}
	llm.Register(first)
	llm.Register(second)
	mgr.SetLLMBackend(first.name, first.Launch)
	mgr.SetLLMBackendObj(first)
	s := &Server{cfg: config.DefaultConfig(), cfgPath: filepath.Join(t.TempDir(), "config.yaml"),
		manager: mgr, availableBackends: []string{first.name, second.name}}
	w := httptest.NewRecorder()
	s.handleBackendsActive(w, httptest.NewRequest(http.MethodPost, "/api/backends/active", strings.NewReader(`{"name":"probe-second"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("POST: %d %s", w.Code, w.Body.String())
	}
	dir := t.TempDir()
	mgr.AllowProjectRoot(dir)
	if _, err := mgr.Start(context.Background(), "echo hi", "", dir, nil); err != nil {
		t.Fatal(err)
	}
	if len(launched) != 1 || launched[0] != second.name {
		t.Fatalf("launched %v; want [%s]", launched, second.name)
	}
}
