package server

import (
	"context"
	"net/http"
	"path/filepath"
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
