package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Source: docs/commands.md, chat timeline: release_plans=on groups the summary by release plan.
func TestTimelineReleaseChatSendsTheArgument(t *testing.T) {
	var gotQuery string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/autonomous/timeline", func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"today":"2026-11-02T00:00:00Z","projects":[{"project":"/p","automata":[{"id":"a","title":"Held","status":"running","stages":[]}]}],"counts":{},"release_plans":[{"id":"r1","title":"Ten","release":"10.0","automaton_ids":["a"]}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	router := loopbackRouter(t, srv)
	send := func(line string) string {
		gotQuery = "not asked"
		return strings.Join(router.HandleTestMessage(line), "\n")
	}

	out := send("timeline release_plans=on")
	if gotQuery != "release_plans=true" || !strings.Contains(out, "Release plan: Ten (10.0)") {
		t.Errorf("on: query %q, reply %q", gotQuery, out)
	}
	send("timeline release_plans=off")
	if gotQuery != "" {
		t.Errorf("off: query %q", gotQuery)
	}
	out = send("timeline release_plans=maybe")
	if gotQuery != "not asked" || !strings.Contains(out, "usage: timeline") {
		t.Errorf("bad value: query %q, reply %q", gotQuery, out)
	}
}
