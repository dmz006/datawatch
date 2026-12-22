package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Source: ledger-intent.tsv 10-F049 item 2, "total free slots and which node the next worker takes".
func TestCapacityText_CommReplyShowsPoolSummary(t *testing.T) {
	for _, c := range []struct{ body, want string }{
		{`{"pool_summary":{"free_slots":3,"next_node":"big"}}`, "Free worker slots: 3; next worker node: big"},
		{`{"pool_summary":{"free_slots":0,"next_node":""}}`, "Free worker slots: 0; next worker node: none"},
		{`{}`, ""},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(c.body))
		}))
		r := loopbackRouter(t, srv)
		got := captureSends(r, func() { r.handleCapacity() })
		srv.Close()
		if c.want == "" && strings.Contains(got, "Free worker slots") {
			t.Fatalf("a daemon with no pool_summary must add no line:\n%s", got)
		}
		if !strings.Contains(got, c.want) {
			t.Fatalf("missing %q in reply:\n%s", c.want, got)
		}
	}
}
