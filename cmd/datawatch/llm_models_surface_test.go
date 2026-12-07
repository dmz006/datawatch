package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Source: docs/howto/llm-registry.md, "Models — list, add, remove" (and the
// `datawatch llm models add` line): removing a model leaves the entry's other fields alone.
// The stand-in serves only GET and PUT of /api/llms/{name}; any other route answers 404
// as the daemon's handleLLMs does for "{name}/models" on DELETE.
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
