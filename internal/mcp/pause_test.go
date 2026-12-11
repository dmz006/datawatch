package mcp

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/session"
)

// Source: docs/howto/pause-new-work.md, "A federation peer needs `pause:write`".
func TestPauseSetToolRefusesAPeerWithoutPauseWrite(t *testing.T) {
	dir := t.TempDir()
	mgr, err := session.NewManager("testhost", dir, "/bin/echo", 0)
	if err != nil {
		t.Fatalf("session.NewManager: %v", err)
	}
	allowTestTemp(mgr)
	trackSessionManager(t, mgr)
	mgr.WithFakeTmux()
	s := New("testhost", mgr, &config.MCPConfig{Enabled: true}, dir, Options{Version: "test"})

	var calls []string
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(body)))
		_, _ = w.Write([]byte(`{"paused":true}`))
	}))
	t.Cleanup(web.Close)
	s.webPort = web.Listener.Addr().(*net.TCPAddr).Port
	args := map[string]any{"scope": "global", "reason": "freeze"}

	failed, text := callProduced(t, s, peerContext(federation.CapPauseRead), "pause_set", args)
	if !failed || !strings.Contains(text, "lacks capability: "+federation.CapPauseWrite) {
		t.Fatalf("peer without pause:write: failed=%v text=%q", failed, text)
	}
	if len(calls) != 0 {
		t.Fatalf("a refused peer reached the web API: %v", calls)
	}

	failed, text = callProduced(t, s, peerContext(federation.CapPauseWrite), "pause_set", args)
	if failed || text != `{"paused":true}` {
		t.Fatalf("peer with pause:write: failed=%v text=%q", failed, text)
	}
	want := []string{`POST /api/pause {"reason":"freeze","scope":"global"}`}
	if !slices.Equal(calls, want) {
		t.Fatalf("loopback calls = %v, want %v", calls, want)
	}

	failed, _ = callProduced(t, s, context.Background(), "pause_set", args)
	if failed {
		t.Fatal("a call with no peer (the operator) must still pass")
	}
}
