package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/session"
)

// sendFixture is a data directory holding one session of the given backend
// family, and a stand-in tmux on PATH. typedDirectly returns what the command
// line gave to tmux.
func sendFixture(t *testing.T, family string) (cfg *config.Config, typedDirectly func() string) {
	t.Helper()
	dir := t.TempDir()
	calls := filepath.Join(dir, "tmux-calls")
	script := "#!/bin/sh\necho \"$@\" >> '" + calls + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DATAWATCH_TOKEN", "")
	t.Setenv("DATAWATCH_SESSION_ID", "") // a person's send, also when a session runs the tests

	store, err := session.NewStore(filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(&session.Session{ID: "ab12", FullID: "box-ab12", TmuxSession: "cs-box-ab12", BackendFamily: family}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	cfg = &config.Config{DataDir: dir}
	cfg.Server.Token = "test-token"
	return cfg, func() string {
		raw, err := os.ReadFile(calls)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return string(raw)
	}
}

func targetDaemon(t *testing.T, url string) {
	t.Helper()
	origName, origURL := serverName, serverURL
	t.Cleanup(func() { serverName, serverURL = origName, origURL })
	serverName, serverURL = "", url
}

type daemonReply struct {
	status int
	body   string
}

// hangUp makes the stand-in daemon drop the connection without an answer.
var hangUp = daemonReply{}

func standInDaemon(t *testing.T, send, command daemonReply) (paths func() []string) {
	t.Helper()
	var mu sync.Mutex // the handler goroutines append while the test reads
	var seen []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path)
		mu.Unlock()
		_, _ = io.Copy(io.Discard, r.Body)
		reply := command
		if r.URL.Path == "/api/sessions/send" {
			reply = send
		}
		if reply == hangUp {
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(reply.status)
		_, _ = io.WriteString(w, reply.body)
	}))
	t.Cleanup(ts.Close)
	targetDaemon(t, ts.URL)
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
}

// noDaemon points the command line at an address nothing listens on.
func noDaemon(t *testing.T) {
	t.Helper()
	ts := httptest.NewServer(http.NotFoundHandler())
	url := ts.URL
	ts.Close()
	targetDaemon(t, url)
}

func TestSessionSendReportsTheDaemonsAnswer(t *testing.T) {
	ok := daemonReply{200, `{"ok":true}`}
	notFound := daemonReply{404, "404 page not found\n"}
	cases := []struct {
		name          string
		send, command daemonReply
		wantErr       string // empty: the send succeeded
		wantRequests  int
	}{
		{name: "accepted", send: ok, wantRequests: 1},
		{name: "refused", send: daemonReply{400, `{"ok":false,"error":"not typed: for a reason"}`}, wantErr: "not typed: for a reason", wantRequests: 1},
		{name: "unauthorized", send: daemonReply{401, "unauthorized\n"}, wantErr: "unauthorized", wantRequests: 1},
		{name: "server error without a body", send: daemonReply{status: 500}, wantErr: "500", wantRequests: 1},
		{name: "older daemon accepts", send: notFound, command: daemonReply{200, `{"code":"input_sent","args":["ab12"],"failed":false}`}, wantRequests: 2},
		{name: "older daemon refuses", send: notFound, command: daemonReply{200, `{"code":"command_error","args":["not typed: for a reason"],"failed":true}`}, wantErr: "not typed: for a reason", wantRequests: 2},
		{name: "older daemon refuses with a code the catalog lacks", send: notFound, command: daemonReply{200, `{"code":"no_such_code","args":[],"failed":true}`}, wantErr: "no_such_code", wantRequests: 2},
		{name: "older daemon answers in the old format", send: notFound, command: daemonReply{200, `{"result":"Error: not typed"}`}, wantErr: "the daemon's answer could not be read, so the input may not have been sent", wantRequests: 2},
		{name: "no send endpoint and command refused", send: notFound, command: daemonReply{403, "forbidden\n"}, wantErr: "forbidden", wantRequests: 2},
		{name: "no send endpoint and answer unreadable", send: notFound, command: daemonReply{200, "<html>"}, wantErr: "could not be read", wantRequests: 2},
		{name: "no send endpoint and then no answer", send: notFound, command: hangUp, wantErr: "404", wantRequests: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, typedDirectly := sendFixture(t, "claude-code")
			requests := standInDaemon(t, tc.send, tc.command)
			err := runSessionSend(cfg, "ab12", "hello there")
			switch {
			case tc.wantErr == "" && err != nil:
				t.Errorf("err = %v, want success", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Errorf("err = %v, want it to contain %q", err, tc.wantErr)
			}
			// A client may repeat a request whose connection dropped.
			if got := requests(); len(got) < tc.wantRequests || (tc.command != hangUp && len(got) != tc.wantRequests) {
				t.Errorf("requests = %v, want %d", got, tc.wantRequests)
			}
			if got := typedDirectly(); got != "" {
				t.Errorf("typed into the terminal after a daemon answer: %q", got)
			}
		})
	}
}

func TestSessionSendDirectTerminalFallback(t *testing.T) {
	daemons := map[string]func(*testing.T){
		"daemon down":   noDaemon,
		"request error": func(t *testing.T) { standInDaemon(t, hangUp, hangUp) },
	}
	for name, daemon := range daemons {
		for _, family := range []string{"ollama", "openwebui"} {
			t.Run(name+"/"+family, func(t *testing.T) {
				cfg, typedDirectly := sendFixture(t, family)
				daemon(t)
				if err := runSessionSend(cfg, "ab12", "hello there"); !errors.Is(err, session.ErrNoChatRoute) {
					t.Errorf("err = %v, want ErrNoChatRoute", err)
				}
				if got := typedDirectly(); got != "" {
					t.Errorf("typed into the terminal: %q", got)
				}
			})
		}
		for _, family := range []string{"claude-code", "shell"} {
			t.Run(name+"/"+family, func(t *testing.T) {
				cfg, typedDirectly := sendFixture(t, family)
				daemon(t)
				if err := runSessionSend(cfg, "ab12", "hello there"); err != nil {
					t.Fatalf("runSessionSend: %v", err)
				}
				if got := typedDirectly(); !strings.Contains(got, "hello there") || !strings.Contains(got, "Enter") {
					t.Errorf("not typed into the terminal: %q", got)
				}
			})
		}
	}
}
