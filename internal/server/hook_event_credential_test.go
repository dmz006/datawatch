package server

// Source: docs/howto/claude-hooks.md, a session's credential is good only for its own hook reports.

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/auth"
	"github.com/dmz006/datawatch/internal/hookinstaller"
)

const (
	hookTestAdmin = "admin-token-of-the-hook-test"
	hookTestStop  = `{"event":"Stop"}`
)

func hookTestServer(t *testing.T, a, b string) (*Server, *auth.SessionTokenStore) {
	t.Helper()
	s := newTestServer(t, nil, nil)
	s.token = hookTestAdmin
	st, err := auth.NewSessionTokenStore("")
	if err != nil {
		t.Fatal(err)
	}
	s.SetSessionTokenStore(st)
	seedSession(t, s, a, "testhost-"+a, "")
	seedSession(t, s, b, "testhost-"+b, "")
	return s, st
}

func hookTestMint(t *testing.T, st *auth.SessionTokenStore, owner string, caps ...string) string {
	t.Helper()
	tok, err := st.Mint(owner, caps)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestStopEventAcceptedWithTheSessionsOwnCredential(t *testing.T) {
	s, st := hookTestServer(t, "hka1", "hkb1")
	tokA := hookTestMint(t, st, "hook:testhost-hka1", "sessions:hook_event")
	tokB := hookTestMint(t, st, "hook:testhost-hkb1", "sessions:hook_event")
	const pathA = "/api/sessions/testhost-hka1/hook-event"

	if code := postResult(t, s, pathA, tokB, hookTestStop); code != http.StatusForbidden {
		t.Errorf("another session's credential: code %d, want 403", code)
	}
	if code := postResult(t, s, pathA, "", hookTestStop); code != http.StatusUnauthorized {
		t.Errorf("no credential: code %d, want 401", code)
	}
	if ev := HookBoardFor("testhost-hka1").LastEvent; ev != nil {
		t.Errorf("a refused report reached the status board: %q", ev.Event)
	}
	if code := postResult(t, s, pathA, tokA, hookTestStop); code != http.StatusOK {
		t.Fatalf("own credential: code %d, want 200", code)
	}
	if ev := HookBoardFor("testhost-hka1").LastEvent; ev == nil || ev.Event != "Stop" {
		t.Error("the accepted Stop is not on the status board")
	}
	if code := postResult(t, s, "/api/sessions/hka1/hook-event", tokA, hookTestStop); code != http.StatusOK {
		t.Errorf("own credential, short id: code %d, want 200", code)
	}
	if code := postResult(t, s, "/api/sessions/hkb1/hook-event", tokA, hookTestStop); code != http.StatusForbidden {
		t.Errorf("another session's short id: code %d, want 403", code)
	}

	t.Run("installed hook script", func(t *testing.T) {
		if _, err := exec.LookPath("curl"); err != nil {
			t.Skip("curl not found")
		}
		ts := httptest.NewServer(s.fedAuthMiddleware(http.HandlerFunc(s.handleSessionSubpath)))
		defer ts.Close()
		dir := t.TempDir()
		if err := hookinstaller.Install(dir, "testhost-hkb1", ts.URL, ""); err != nil {
			t.Fatal(err)
		}
		run := func(sid, tok string) {
			cmd := exec.Command("bash", filepath.Join(dir, ".claude", "sprint", "post-event.sh"), "Stop")
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "DATAWATCH_SESSION_ID=" + sid, "DATAWATCH_HOOK_TOKEN=" + tok}
			if err := cmd.Run(); err != nil {
				t.Fatalf("hook script: %v", err)
			}
		}
		run("testhost-hkb1", tokA)
		if HookBoardFor("testhost-hkb1").LastEvent != nil {
			t.Error("the script reported for B with A's credential")
		}
		run("testhost-hkb1", tokB)
		if ev := HookBoardFor("testhost-hkb1").LastEvent; ev == nil || ev.Event != "Stop" {
			t.Error("the script's Stop did not reach the daemon with the session's own credential")
		}
	})
}

func TestHookCredentialIsRefusedEverywhereElse(t *testing.T) {
	s, st := hookTestServer(t, "hka2", "hkb2")
	tok := hookTestMint(t, st, "hook:testhost-hka2", "sessions:hook_event")
	reached := false
	// The stand-in checks no capability, so only the sign-in step can refuse.
	h := s.fedAuthMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))
	call := func(method, path, token string) int {
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr.Code
	}
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/sessions"},
		{http.MethodGet, "/api/sessions/testhost-hka2"},
		{http.MethodPost, "/api/sessions/testhost-hka2/result"},
		{http.MethodPut, "/api/config"},
		{http.MethodGet, "/api/sessions/testhost-hka2/hook-event"},
		{http.MethodPost, "/api/sessions/testhost-hkb2/hook-event"},
		{http.MethodPost, "/api/sessions/testhost-hka2/hook-event/"},
		{http.MethodPost, "/api/sessions/testhost-hka2/x/hook-event"},
		{http.MethodPost, "/api/sessions//hook-event"},
		{http.MethodGet, "/ws"},
		{http.MethodGet, "/remote/peer/"},
	} {
		reached = false
		if code := call(c.method, c.path, tok); code != http.StatusForbidden || reached {
			t.Errorf("%s %s: code %d reached=%v, want 403 at sign-in", c.method, c.path, code, reached)
		}
	}
	if code := call(http.MethodPost, "/api/sessions/testhost-hka2/hook-event", tok); code != http.StatusOK {
		t.Errorf("own hook event: code %d, want 200", code)
	}
	stray := hookTestMint(t, st, "instance:tool", "sessions:hook_event")
	if code := call(http.MethodPost, "/api/sessions/testhost-hka2/hook-event", stray); code != http.StatusForbidden {
		t.Errorf("an owner that is no session: code %d, want 403", code)
	}
}

// Source: docs/howto/claude-hooks.md, reports sent with the hook credential are not added to the trace.
func TestHookReportsStayOutOfTheSessionTrace(t *testing.T) {
	s, st := hookTestServer(t, "hka4", "hkb4")
	rec := &fakeTraceRecorder{}
	s.SetTraceRecorder(rec)
	tok := hookTestMint(t, st, "hook:testhost-hka4", "sessions:hook_event")
	if code := postResult(t, s, "/api/sessions/testhost-hka4/hook-event", tok, hookTestStop); code != http.StatusOK {
		t.Fatalf("code %d, want 200", code)
	}
	writer := hookTestMint(t, st, "testhost-hkb4", "config:write")
	if code := postResult(t, s, "/api/sessions/testhost-hkb4/hook-event", writer, hookTestStop); code != http.StatusOK {
		t.Fatalf("code %d, want 200", code)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if _, traced := rec.got["hook:testhost-hka4"]; traced || len(rec.got) != 1 {
		t.Errorf("traced sessions: %v, want only the one that used its own credential", rec.got)
	}
}

func TestHookEventKeepsTodaysCallers(t *testing.T) {
	s, st := hookTestServer(t, "hka3", "hkb3")
	const path = "/api/sessions/testhost-hka3/hook-event"
	if code := postResult(t, s, path, hookTestAdmin, hookTestStop); code != http.StatusOK {
		t.Errorf("admin token: code %d, want 200", code)
	}
	writer := hookTestMint(t, st, "testhost-hkb3", "config:write", "sessions:read")
	if code := postResult(t, s, path, writer, hookTestStop); code != http.StatusOK {
		t.Errorf("session credential with config:write: code %d, want 200", code)
	}
	result := hookTestMint(t, st, "testhost-hka3", "sessions:result_write")
	if code := postResult(t, s, path, result, hookTestStop); code != http.StatusForbidden {
		t.Errorf("session credential without config:write: code %d, want 403", code)
	}
	s.token = ""
	if code := postResult(t, s, path, "", hookTestStop); code != http.StatusOK {
		t.Errorf("daemon with no token: code %d, want 200", code)
	}
	if code := postResult(t, s, path, "left-over", hookTestStop); code != http.StatusOK {
		t.Errorf("daemon with no token, header sent: code %d, want 200", code)
	}
}
