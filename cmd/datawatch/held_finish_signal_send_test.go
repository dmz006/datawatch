package main

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/session"
)

func stdoutOf(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = orig }()
	fn()
	_ = w.Close()
	b, _ := io.ReadAll(r)
	return string(b)
}

// A held reply is a 2xx answer: it must not read as a sent message.
func TestSessionSendCommandSaysAMessageIsHeld(t *testing.T) {
	t.Setenv("DATAWATCH_SESSION_ID", "")
	cfg, typedDirectly := sendFixture(t, "claude-code")
	requests := standInDaemon(t, daemonReply{http.StatusAccepted, `{"ok":false,"held":true,"schedule_id":"ab","error":"not typed yet: held as ab"}`}, daemonReply{})
	var err error
	out := stdoutOf(t, func() { err = runSessionSend(cfg, "ab12", "hello there") })
	if err != nil || !strings.Contains(out, "Held, not yet typed") || strings.Contains(out, "Input sent") {
		t.Errorf("err = %v, output %q; want the held notice", err, out)
	}
	if got := requests(); len(got) != 1 || typedDirectly() != "" {
		t.Errorf("requests %v, typed %q", got, typedDirectly())
	}
}

// Run inside a session, the send has one route: the daemon's send endpoint,
// which looks at the input box. The older command route and the terminal do
// not.
func TestSessionSendFromASessionUsesNoUncheckedRoute(t *testing.T) {
	ok := daemonReply{200, `{"code":"command_output","args":["[ab12] Input sent."],"failed":false}`}
	for name, tc := range map[string]struct {
		daemon  func(*testing.T) func() []string
		wantErr string
	}{
		"daemon down": {func(t *testing.T) func() []string { noDaemon(t); return nil }, "could not be reached"},
		"no answer":   {func(t *testing.T) func() []string { return standInDaemon(t, hangUp, ok) }, "could not be reached"},
		"no endpoint": {func(t *testing.T) func() []string {
			return standInDaemon(t, daemonReply{404, "404 page not found\n"}, ok)
		}, "404"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, typedDirectly := sendFixture(t, "claude-code")
			t.Setenv("DATAWATCH_SESSION_ID", "box-cd34")
			requests := tc.daemon(t)
			var err error
			out := stdoutOf(t, func() { err = runSessionSend(cfg, "ab12", "hello there") })
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) || strings.Contains(out, "Input sent") {
				t.Errorf("err = %v, output %q; want an error with %q", err, out, tc.wantErr)
			}
			if requests != nil {
				for _, p := range requests() {
					if p != "/api/sessions/send" {
						t.Errorf("used the unchecked route %s", p)
					}
				}
			}
			if got := typedDirectly(); got != "" {
				t.Errorf("typed into the terminal: %q", got)
			}
		})
	}
}

// With no daemon, a send from a session to a signalled worker is still named on
// the worker's timeline.
func TestSessionSendFromASessionToASignalledWorkerIsNamed(t *testing.T) {
	cfg, typedDirectly := sendFixture(t, "pi")
	t.Setenv("DATAWATCH_SESSION_ID", "box-cd34")
	noDaemon(t)
	store, err := session.NewStore(filepath.Join(cfg.DataDir, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	sess, found := store.Get("box-ab12")
	if !found {
		t.Fatal("fixture session missing")
	}
	sess.State, sess.OneShot = session.StateRunning, true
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
	if err := runSessionSend(cfg, "ab12", "MSG-from-session"); !errors.Is(err, session.ErrSessionFinishing) {
		t.Errorf("err = %v, want ErrSessionFinishing", err)
	}
	line, rerr := os.ReadFile(filepath.Join(cfg.DataDir, "sessions", sess.FullID, "timeline.md"))
	if rerr != nil || !strings.Contains(string(line), "MSG-from-session") {
		t.Errorf("the timeline does not name what was not delivered: %v %q", rerr, line)
	}
	if got := typedDirectly(); got != "" {
		t.Errorf("typed into the terminal: %q", got)
	}
}
