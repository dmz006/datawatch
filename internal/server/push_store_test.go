package server

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/secfile"
)

// restartPushHub replaces the process-wide hub with a new one that reads path,
// as a restarted daemon does. The original hub comes back when the test ends.
func restartPushHub(t *testing.T, path string, key []byte) *pushHub {
	t.Helper()
	saved := globalPushHub
	t.Cleanup(func() { globalPushHub = saved })
	h := &pushHub{subscribers: map[string]map[string]*pushClient{}}
	if err := h.openStore(path, key); err != nil {
		t.Fatal(err)
	}
	globalPushHub = h
	return h
}

// Mobile push registrations are still there after a daemon restart. With
// encryption on, the file that holds their bearer tokens is sealed, and the
// tokens are never logged.
func TestPushRegistrationsSurviveRestartSealed(t *testing.T) {
	var logged bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(prev) })

	path := filepath.Join(t.TempDir(), "push_registrations.json")
	key := []byte("0123456789abcdef0123456789abcdef")
	s := bl90Server(t)
	call := func(h http.HandlerFunc, method, body string) {
		t.Helper()
		rr := httptest.NewRecorder()
		h(rr, httptest.NewRequest(method, "/api/push/register", strings.NewReader(body)))
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", method, rr.Code, rr.Body.String())
		}
	}

	restartPushHub(t, path, key)
	// SSE markers (client_id set) are never dialed, so no DNS is needed.
	call(s.handlePushRegister, http.MethodPost,
		`{"endpoint":"https://self/api/push/alerts","client_id":"phone-1","token":"tok-SECRET-1","keys":{"p256dh":"pk-1","auth":"auth-SECRET-1"}}`)
	call(s.handlePushRegister, http.MethodPost,
		`{"endpoint":"https://self/api/push/alerts","client_id":"phone-2","token":"tok-SECRET-2"}`)
	before := append([]pushRegistration(nil), globalPushHub.registered...)

	h := restartPushHub(t, path, key)
	if len(h.registered) != 2 {
		t.Fatalf("after restart: %d registrations, want 2", len(h.registered))
	}
	for i, want := range before {
		got := h.registered[i]
		if got.ID != want.ID || got.ClientID != want.ClientID || got.Endpoint != want.Endpoint ||
			got.Token != want.Token || !got.RegisteredAt.Equal(want.RegisteredAt) {
			t.Fatalf("registration %d changed over the restart (id %s)", i, want.ID)
		}
	}
	if k := h.registered[0].Keys; k == nil || k.P256DH != "pk-1" || k.Auth != "auth-SECRET-1" {
		t.Fatal("web-push keys changed over the restart")
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !secfile.IsEncrypted(raw) || strings.Contains(string(raw), "SECRET") {
		t.Fatal("registration file is not sealed")
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v, want 0600", fi.Mode().Perm())
	}

	// A removed registration does not come back.
	call(s.handlePushUnregister, http.MethodDelete, `{"id":"`+before[0].ID+`"}`)
	h = restartPushHub(t, path, key)
	if len(h.registered) != 1 || h.registered[0].ClientID != "phone-2" {
		t.Fatalf("after unregister and restart: %d registrations", len(h.registered))
	}
	if strings.Contains(logged.String(), "SECRET") {
		t.Fatal("a token or auth key was logged")
	}
}

// A file that cannot be read is reported without its content and is never
// overwritten. With encryption off the file is plain, mode 0600.
func TestPushRegistrationsUnreadableFileIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "push_registrations.json")
	const bad = `[{"registered_at":"tok-SECRET-misplaced"}]`
	if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &pushHub{subscribers: map[string]map[string]*pushClient{}}
	err := h.openStore(path, nil)
	if err == nil {
		t.Fatal("want an error for an unreadable file")
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Fatal("the error carries file content")
	}
	h.mu.Lock()
	h.registered = append(h.registered, pushRegistration{ID: "r"})
	h.saveLocked()
	h.mu.Unlock()
	if raw, _ := os.ReadFile(path); string(raw) != bad {
		t.Fatal("unreadable file was overwritten")
	}
}
