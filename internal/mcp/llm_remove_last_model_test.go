package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	mcpsdk "github.com/mark3labs/mcp-go/mcp"

	"github.com/dmz006/datawatch/internal/inference"
)

// llmEntryDaemon stands in for the /api/llms/{name} route: GET returns the entry, PUT decodes,
// expands `model` and updates the registry, as handleLLMs does.
func llmEntryDaemon(t *testing.T, entry inference.LLM) (*Server, *inference.Registry) {
	t.Helper()
	reg := inference.NewRegistry()
	if err := reg.Add(&entry); err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/llms/"+entry.Name {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet:
			cur, _ := reg.Get(entry.Name)
			_ = json.NewEncoder(w).Encode(cur)
		case http.MethodPut:
			cur, _ := reg.Get(entry.Name)
			l := *cur
			raw, _ := io.ReadAll(r.Body)
			var sent map[string]json.RawMessage
			if json.Unmarshal(raw, &sent) == nil && sent["models"] != nil {
				l.Models = nil
			}
			if err := json.Unmarshal(raw, &l); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			l.ApplyModelMigration()
			if err := reg.Update(&l); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(web.Close)
	return &Server{webPort: web.Listener.Addr().(*net.TCPAddr).Port}, reg
}

func removeModelCall(t *testing.T, s *Server, name, model, node string) {
	t.Helper()
	args := map[string]any{"llm": name, "model": model}
	if node != "" {
		args["node"] = node
	}
	req := mcpsdk.CallToolRequest{}
	req.Params.Arguments = args
	if _, err := s.handleLLMRemoveModelMCP(context.Background(), req); err != nil {
		t.Fatalf("remove %s: %v", model, err)
	}
}

// Source: docs/howto/llm-registry.md "Back-compat: single Model field" (the daemon expands `model` only when `models` is absent).
func TestLLMRemoveLastModelStaysRemoved(t *testing.T) {
	s, reg := llmEntryDaemon(t, inference.LLM{
		Name: "my-ollama", Kind: inference.KindOllama, Model: "qwen3:32b",
		Models: []inference.EnabledModel{{Node: "gpu-box", Model: "qwen3:32b"}},
	})
	removeModelCall(t, s, "my-ollama", "qwen3:32b", "")
	got, _ := reg.Get("my-ollama")
	if len(got.Models) != 0 || got.Model != "" {
		t.Fatalf("after removing the last model: models=%v model=%q, want neither", got.Models, got.Model)
	}
}

// Source: docs/howto/llm-registry.md "Back-compat: single Model field": removing a model also clears `model` when no remaining entry uses it.
func TestLLMRemoveOneOfSeveralClearsTheSingleModelOnlyWhenNoPairUsesIt(t *testing.T) {
	entry := inference.LLM{
		Name: "my-ollama", Kind: inference.KindOllama, Model: "qwen3:32b",
		Models: []inference.EnabledModel{{Node: "gpu-a", Model: "qwen3:32b"}, {Node: "gpu-b", Model: "qwen3:32b"}, {Node: "gpu-a", Model: "llama3:8b"}},
	}
	s, reg := llmEntryDaemon(t, entry)

	removeModelCall(t, s, "my-ollama", "qwen3:32b", "gpu-a")
	got, _ := reg.Get("my-ollama")
	if got.Model != "qwen3:32b" || len(got.Models) != 2 {
		t.Fatalf("a kept pair still uses qwen3:32b: models=%v model=%q, want model kept", got.Models, got.Model)
	}
	removeModelCall(t, s, "my-ollama", "qwen3:32b", "gpu-b")
	got, _ = reg.Get("my-ollama")
	if got.Model != "" || len(got.Models) != 1 || got.Models[0].Model != "llama3:8b" {
		t.Fatalf("no kept pair uses qwen3:32b: models=%v model=%q, want only llama3:8b and no model", got.Models, got.Model)
	}
}

// Source: docs/howto/llm-registry.md "Back-compat: single Model field": removing a model that is not `model` leaves `model` as it was.
func TestLLMRemoveOtherModelKeepsTheSingleModel(t *testing.T) {
	s, reg := llmEntryDaemon(t, inference.LLM{
		Name: "my-ollama", Kind: inference.KindOllama, Model: "qwen3:32b",
		Models: []inference.EnabledModel{{Model: "qwen3:32b"}, {Model: "llama3:8b"}},
	})
	removeModelCall(t, s, "my-ollama", "llama3:8b", "")
	got, _ := reg.Get("my-ollama")
	if got.Model != "qwen3:32b" || len(got.Models) != 1 || got.Models[0].Model != "qwen3:32b" {
		t.Fatalf("models=%v model=%q, want only qwen3:32b with model unchanged", got.Models, got.Model)
	}
}
