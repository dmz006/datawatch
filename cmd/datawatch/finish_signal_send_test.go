package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/session"
)

// With no daemon answering, `session send` types into the terminal itself. It
// must not do that for a one-shot worker that has signalled.
func TestSessionSendWithNoDaemonRefusesASignalledWorker(t *testing.T) {
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", t.TempDir())
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close() // nothing answers here
	cfg := &config.Config{DataDir: t.TempDir()}
	cfg.Server.Port = port
	store, err := session.NewStore(filepath.Join(cfg.DataDir, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	sess := &session.Session{ID: "cd34", FullID: "h-cd34", State: session.StateRunning, OneShot: true,
		BackendFamily: "pi", TmuxSession: "cs-finish-signal-test-cd34"}
	if err := store.Save(sess); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cfg.DataDir, "sessions", sess.FullID, "finish")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "finished"), []byte("done\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = runSessionSend(cfg, "cd34", "MSG-cli-offline")
	if err == nil || !strings.Contains(err.Error(), "said it is finished") {
		t.Fatalf("runSessionSend = %v, want the refusal", err)
	}
	line, rerr := os.ReadFile(filepath.Join(cfg.DataDir, "sessions", sess.FullID, "timeline.md"))
	if rerr != nil || !strings.Contains(string(line), "input-not-delivered") || !strings.Contains(string(line), "MSG-cli-offline") {
		t.Errorf("the timeline does not name what was not delivered: %v %q", rerr, line)
	}
}
