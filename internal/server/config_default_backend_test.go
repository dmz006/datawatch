// Source: docs/config-reference.yaml, session.llm_backend: the value is one of the listed adapter names.

package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

func TestConfigPut_DefaultBackendMustBeAnAdapterName(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	s := &Server{cfg: config.DefaultConfig(), cfgPath: cfgPath, availableBackends: []string{"claude-code", "ollama"}}

	code, body := putConfigRaw(t, s, map[string]interface{}{"session.llm_backend": "my-ollama"})
	if code != http.StatusBadRequest || !strings.Contains(body, "claude-code, ollama") {
		t.Fatalf("PUT of an LLM entry name: %d %q, want 400 naming the adapters", code, body)
	}
	if got := s.cfg.Session.LLMBackend; got != "claude-code" {
		t.Fatalf("llm_backend = %q after a refused PUT", got)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("a refused PUT wrote the config file (stat err %v)", err)
	}

	if code, body := putConfigRaw(t, s, map[string]interface{}{"session.llm_backend": "ollama"}); code != http.StatusOK {
		t.Fatalf("PUT of an adapter name: %d %q", code, body)
	}
	if got := s.cfg.Session.LLMBackend; got != "ollama" {
		t.Fatalf("llm_backend = %q, want ollama", got)
	}
}
