package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dmz006/datawatch/internal/inference"
)

func putLLMBody(t *testing.T, srv *Server, name string, body map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPut, "/api/llms/"+name, bytes.NewReader(raw))
	req.URL.Path = "/api/llms/" + name
	w := httptest.NewRecorder()
	srv.handleLLMs(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("put: status %d body: %s", w.Code, w.Body.String())
	}
}

// Source: docs/howto/llm-registry.md tool table, llm_remove_model "Remove an enabled model": the other models stay as they were.
func TestHandleLLMs_Put_RemovingFirstModelKeepsNextModelsOwnValues(t *testing.T) {
	srv := newLLMServer(t)
	rate := 0.5
	_ = srv.inferenceReg.Add(&inference.LLM{
		Name: "my-ollama", Kind: inference.KindOllama,
		Models: []inference.EnabledModel{
			{Node: "gpu-a", Model: "qwen3:32b", InPerK: &rate},
			{Model: "llama3:8b"},
		},
	})
	putLLMBody(t, srv, "my-ollama", map[string]any{
		"models": []any{map[string]any{"model": "llama3:8b"}},
		"model":  "",
	})
	got, _ := srv.inferenceReg.Get("my-ollama")
	if len(got.Models) != 1 || got.Models[0].Model != "llama3:8b" {
		t.Fatalf("models = %+v, want only llama3:8b", got.Models)
	}
	if got.Models[0].Node != "" || got.Models[0].InPerK != nil {
		t.Fatalf("remaining model took the removed one's values: %+v", got.Models[0])
	}
}

// Source: docs/howto/llm-registry.md "Back-compat: single Model field": a body without `models` leaves the stored list alone.
func TestHandleLLMs_Put_WithoutModelsKeepsStoredList(t *testing.T) {
	srv := newLLMServer(t)
	_ = srv.inferenceReg.Add(&inference.LLM{
		Name: "my-ollama", Kind: inference.KindOllama,
		Models: []inference.EnabledModel{{Node: "gpu-a", Model: "qwen3:32b"}},
	})
	putLLMBody(t, srv, "my-ollama", map[string]any{"max_inflight": 3})
	got, _ := srv.inferenceReg.Get("my-ollama")
	if len(got.Models) != 1 || got.Models[0].Node != "gpu-a" || got.Models[0].Model != "qwen3:32b" {
		t.Fatalf("models = %+v, want the stored list unchanged", got.Models)
	}
}
