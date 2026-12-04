package main

// docs/commands.md "datawatch session stop-all": equivalent to kill on each
// active session. With the daemon running, `session kill` goes through the
// daemon; stop-all must too, or the daemon later records the closed pane as
// complete (seen live in a sandbox daemon, 2026-12-02).

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/dmz006/datawatch/internal/session"
)

func TestStopAllWithDaemonUpAsksTheDaemonToKillEachSession(t *testing.T) {
	cfg := oneRunningSession(t)
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Text string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		asked = append(asked, body.Text)
		mu.Unlock()
	}))
	_ = srv.Listener.Close()
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(cfg.Server.Port))
	if err != nil {
		t.Skip("port taken: ", err)
	}
	srv.Listener = l
	srv.Start()
	defer srv.Close()

	marker := filepath.Join(t.TempDir(), "tmux-called")
	bin := t.TempDir()
	touch, err := exec.LookPath("touch")
	if err != nil {
		t.Skip("no touch")
	}
	script := "#!/bin/sh\n" + touch + " " + marker + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	captureStdout(t, func() {
		if err := runSessionStopAll(cfg); err != nil {
			t.Fatal(err)
		}
	})

	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 1 || asked[0] != "kill aa11" {
		t.Errorf("daemon was asked %q, want one \"kill aa11\"", asked)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the CLI closed the pane itself while the daemon was answering")
	}
	if got := stateIn(t, cfg.DataDir, "h-aa11"); got != session.StateRunning {
		t.Errorf("CLI wrote state %q behind the daemon's back, want the daemon to own the record", got)
	}
}
