package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"
)

// A bridge copy that another session started inside this session's pane
// inherits DATAWATCH_SESSION_ID from that pane, but its own entry names a
// different CLAUDE_SESSION_ID. Such a copy must not announce ready, or it
// takes this session's send port from the real bridge.

type readyRecorder struct {
	mu       sync.Mutex
	sessions []string
}

func (r *readyRecorder) add(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessions = append(r.sessions, id)
}

func (r *readyRecorder) count(id string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, s := range r.sessions {
		if s == id {
			n++
		}
	}
	return n
}

func newReadyDaemon(t *testing.T) (*httptest.Server, *readyRecorder) {
	t.Helper()
	rec := &readyRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/channel/ready" {
			var body struct {
				SessionID string `json:"session_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			rec.add(body.SessionID)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

// startIdentityBridge runs the real bridge main() (via TestMain) with the
// given identity variables. It returns a stop func that kills the bridge.
func startIdentityBridge(t *testing.T, apiURL, claudeSession, paneSession string) (stop func(), stderr *bytes.Buffer) {
	t.Helper()
	cmd := exec.Command(os.Args[0]) // #nosec G204 -- this test binary
	env := []string{runBridgeEnv + "=1", "HOME=" + t.TempDir(), "DATAWATCH_API_URL=" + apiURL}
	if claudeSession != "" {
		env = append(env, "CLAUDE_SESSION_ID="+claudeSession)
	}
	if paneSession != "" {
		env = append(env, "DATAWATCH_SESSION_ID="+paneSession)
	}
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr = &bytes.Buffer{}
	cmd.Stdout = io.Discard
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop = func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	return stop, stderr
}

// waitForAnnounce blocks until the daemon has seen the own session announce,
// or fails the test after a bound.
func waitForAnnounce(t *testing.T, rec *readyRecorder, id string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if rec.count(id) > 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the bridge for %s never announced ready", id)
}

// TestCopyFromAnotherSessionDoesNotAnnounce runs both start orders. The copy
// (own entry = host-other, pane = host-abcd) must never announce; the own
// bridge (entry and pane = host-abcd) must announce in both orders.
func TestCopyFromAnotherSessionDoesNotAnnounce(t *testing.T) {
	const own, other = "host-abcd", "host-other"

	t.Run("copy first", func(t *testing.T) {
		daemon, rec := newReadyDaemon(t)
		stopCopy, copyErr := startIdentityBridge(t, daemon.URL, other, own)
		defer stopCopy()
		time.Sleep(1500 * time.Millisecond) // the copy has announced, if it would
		stopOwn, ownErr := startIdentityBridge(t, daemon.URL, own, own)
		defer stopOwn()
		waitForAnnounce(t, rec, own)
		if n := rec.count(other); n != 0 {
			t.Fatalf("the copy announced ready %d time(s) with session %s; stderr:\n%s", n, other, copyErr)
		}
		_ = ownErr
	})

	t.Run("own first", func(t *testing.T) {
		daemon, rec := newReadyDaemon(t)
		stopOwn, ownErr := startIdentityBridge(t, daemon.URL, own, own)
		defer stopOwn()
		waitForAnnounce(t, rec, own)
		stopCopy, copyErr := startIdentityBridge(t, daemon.URL, other, own)
		defer stopCopy()
		time.Sleep(1500 * time.Millisecond)
		if n := rec.count(other); n != 0 {
			t.Fatalf("the copy announced ready %d time(s) with session %s; stderr:\n%s", n, other, copyErr)
		}
		_ = ownErr
	})
}

// TestOwnBridgeWithoutPaneIdentityStillAnnounces: with no DATAWATCH_SESSION_ID
// (a bridge started outside datawatch, or a launch that carries no pane
// variable), the bridge keeps announcing as before.
func TestOwnBridgeWithoutPaneIdentityStillAnnounces(t *testing.T) {
	daemon, rec := newReadyDaemon(t)
	stop, stderr := startIdentityBridge(t, daemon.URL, "host-abcd", "")
	defer stop()
	waitForAnnounce(t, rec, "host-abcd")
	_ = stderr
}
