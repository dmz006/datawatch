package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dmz006/datawatch/internal/inference"
)

// Source: docs/howto/llm-registry.md tool table, llm_remove_model "Remove an enabled model".
// The stand-in daemon serves GET and PUT of the entry only; any other route 404s as handleLLMs does.
func TestCLILLMModelsRemove_Surface(t *testing.T) {
	stored := map[string]any{
		"name":         "my-ollama",
		"kind":         "ollama",
		"url":          "http://gpu-box:11434",
		"max_inflight": float64(3),
		"models": []any{
			map[string]any{"node": "gpu-box", "model": "qwen3:32b", "in_per_k": 0.5},
			map[string]any{"node": "gpu-box", "model": "llama3:8b"},
		},
	}
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method+" "+r.URL.Path)
		if r.URL.Path != "/api/llms/my-ollama" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(stored)
		case http.MethodPut:
			raw, _ := io.ReadAll(r.Body)
			next := map[string]any{}
			_ = json.Unmarshal(raw, &next)
			stored = next
			_, _ = w.Write([]byte(`{"name":"my-ollama","ok":true}`))
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()
	prev := serverURL
	serverURL = srv.URL
	defer func() { serverURL = prev }()

	c := newLLMModelsCmd()
	c.SetArgs([]string{"remove", "my-ollama", "--node", "gpu-box", "--model", "qwen3:32b"})
	if err := runRunE(t, c); err != nil {
		t.Fatalf("models remove failed (%v); requests: %v", err, methods)
	}
	if stored["url"] != "http://gpu-box:11434" || stored["kind"] != "ollama" || stored["max_inflight"] != float64(3) {
		t.Errorf("other fields changed: %v", stored)
	}
	models, _ := stored["models"].([]any)
	if len(models) != 1 {
		t.Fatalf("models = %v, want only llama3:8b left", models)
	}
	if m, _ := models[0].(map[string]any); m["model"] != "llama3:8b" {
		t.Errorf("remaining model = %v, want llama3:8b", models[0])
	}
}

// llmEntryDaemon stands in for the /api/llms/{name} route: GET returns the entry, PUT decodes,
// expands `model` and updates the registry, as handleLLMs does.
func llmEntryDaemon(t *testing.T, entry inference.LLM) *inference.Registry {
	t.Helper()
	reg := inference.NewRegistry()
	if err := reg.Add(&entry); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	t.Cleanup(srv.Close)
	prev := serverURL
	serverURL = srv.URL
	t.Cleanup(func() { serverURL = prev })
	return reg
}

func removeModelCLI(t *testing.T, args ...string) {
	t.Helper()
	c := newLLMModelsCmd()
	c.SetArgs(append([]string{"remove", "my-ollama"}, args...))
	if err := runRunE(t, c); err != nil {
		t.Fatalf("models remove %v: %v", args, err)
	}
}

// Source: docs/howto/llm-registry.md "Back-compat: single Model field" (the daemon expands `model` only when `models` is absent).
func TestCLILLMModelsRemoveLastModelStaysRemoved(t *testing.T) {
	reg := llmEntryDaemon(t, inference.LLM{
		Name: "my-ollama", Kind: inference.KindOllama, Model: "qwen3:32b",
		Models: []inference.EnabledModel{{Node: "gpu-box", Model: "qwen3:32b"}},
	})
	removeModelCLI(t, "--model", "qwen3:32b")
	got, _ := reg.Get("my-ollama")
	if len(got.Models) != 0 || got.Model != "" {
		t.Fatalf("after removing the last model: models=%v model=%q, want neither", got.Models, got.Model)
	}
}

// Source: docs/howto/llm-registry.md "Back-compat: single Model field": removing a model also clears `model` when no remaining entry uses it.
func TestCLILLMModelsRemoveOneOfSeveralClearsTheSingleModelOnlyWhenNoPairUsesIt(t *testing.T) {
	reg := llmEntryDaemon(t, inference.LLM{
		Name: "my-ollama", Kind: inference.KindOllama, Model: "qwen3:32b",
		Models: []inference.EnabledModel{{Node: "gpu-a", Model: "qwen3:32b"}, {Node: "gpu-b", Model: "qwen3:32b"}, {Node: "gpu-a", Model: "llama3:8b"}},
	})
	removeModelCLI(t, "--model", "qwen3:32b", "--node", "gpu-a")
	got, _ := reg.Get("my-ollama")
	if got.Model != "qwen3:32b" || len(got.Models) != 2 {
		t.Fatalf("a kept pair still uses qwen3:32b: models=%v model=%q, want model kept", got.Models, got.Model)
	}
	removeModelCLI(t, "--model", "qwen3:32b", "--node", "gpu-b")
	got, _ = reg.Get("my-ollama")
	if got.Model != "" || len(got.Models) != 1 || got.Models[0].Model != "llama3:8b" {
		t.Fatalf("no kept pair uses qwen3:32b: models=%v model=%q, want only llama3:8b and no model", got.Models, got.Model)
	}
}

// Source: docs/howto/llm-registry.md "Back-compat: single Model field": removing a model that is not `model` leaves `model` as it was.
func TestCLILLMModelsRemoveOtherModelKeepsTheSingleModel(t *testing.T) {
	reg := llmEntryDaemon(t, inference.LLM{
		Name: "my-ollama", Kind: inference.KindOllama, Model: "qwen3:32b",
		Models: []inference.EnabledModel{{Model: "qwen3:32b"}, {Model: "llama3:8b"}},
	})
	removeModelCLI(t, "--model", "llama3:8b")
	got, _ := reg.Get("my-ollama")
	if got.Model != "qwen3:32b" || len(got.Models) != 1 || got.Models[0].Model != "qwen3:32b" {
		t.Fatalf("models=%v model=%q, want only qwen3:32b with model unchanged", got.Models, got.Model)
	}
}
