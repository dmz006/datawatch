package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Source: docs/commands.md, chat project timeline: release_plan opens an Automation item, and the next page keeps it.
func TestReleaseRowsChatSendsAndRepeatsTheReleasePlan(t *testing.T) {
	var gotQuery string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/projects/acme/timeline", func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"level":"automata","total":2,"has_more":true,"next_cursor":"c2","rows":[{"kind":"automaton","id":"a1","title":"Alpha","status":"waiting"}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	router := loopbackRouter(t, srv)

	out := strings.Join(router.HandleTestMessage("project timeline acme level=automata parent=c1 release_plan=r10"), "\n")
	if gotQuery != "level=automata&parent=c1&release_plan=r10" {
		t.Errorf("query = %q, reply %q", gotQuery, out)
	}
	if !strings.Contains(out, "parent=c1 release_plan=r10 cursor=c2") {
		t.Errorf("the continue line lost the release plan:\n%s", out)
	}
}
