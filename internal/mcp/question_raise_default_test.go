package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

// docs/howto/operator-questions-answering.md "Forced default" and "Recommendation line": every question
// carries a default and may carry a recommendation; AGENT.md surface parity puts both on MCP.
func TestQuestionRaiseDefaultAndRecommendation_MCP(t *testing.T) {
	var gotBody map[string]any
	var calls int
	s := capacityTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		gotBody = nil
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"question":{"id":"q1"}}`))
	})
	raise := func(t *testing.T, extra map[string]any) {
		t.Helper()
		args := map[string]any{"text": "Ship the change now?", "options": "ship,wait", "context": "none"}
		for k, v := range extra {
			args[k] = v
		}
		res, err := s.handleQuestionRaise(context.Background(), callReq(args))
		if err != nil || res == nil || res.IsError {
			t.Fatalf("err=%v res=%+v", err, res)
		}
	}

	t.Run("default and recommendation reach the daemon", func(t *testing.T) {
		raise(t, map[string]any{"default": "wait", "recommend": "ship", "rationale": "tests are green"})
		if gotBody["default"] != "wait" {
			t.Errorf("default = %v, want wait; body %v", gotBody["default"], gotBody)
		}
		rec, ok := gotBody["recommendation"].(map[string]any)
		if !ok || rec["option_id"] != "ship" || rec["rationale"] != "tests are green" {
			t.Errorf("recommendation = %v", gotBody["recommendation"])
		}
	})

	t.Run("hold passes through and an absent default is left to the daemon", func(t *testing.T) {
		raise(t, map[string]any{"default": "hold"})
		if gotBody["default"] != "hold" {
			t.Errorf("default = %v, want hold", gotBody["default"])
		}
		if _, present := gotBody["recommendation"]; present {
			t.Errorf("recommendation sent when none was given: %v", gotBody)
		}
		before := calls
		raise(t, nil)
		if calls != before+1 {
			t.Fatal("a call without a default did not reach the daemon")
		}
		if _, present := gotBody["default"]; present {
			t.Errorf("a default was added by the client: %v", gotBody)
		}
	})
}
