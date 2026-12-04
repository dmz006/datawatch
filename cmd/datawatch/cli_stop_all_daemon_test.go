package main

// docs/commands.md "datawatch session stop-all": equivalent to kill on each
// active session. With the daemon running, `session kill` goes through the
// daemon; stop-all must too, or the daemon later records the closed pane as
// complete (seen live in a sandbox daemon, 2026-12-02).

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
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

// docs/commands.md "datawatch --server <name> <command>": the command targets
// that server, so stop-all must not read or close anything on this host.
func TestStopAllAimedAtAnotherDaemonStopsItsSessionsOnly(t *testing.T) {
	const listing = `[{"id":"bb22","full_id":"r-bb22","state":"running","task":"remote one"},
		{"id":"cc33","full_id":"r-cc33","state":"waiting_input","task":"remote two"},
		{"id":"dd44","full_id":"r-dd44","state":"complete","task":"remote done"}]`
	for _, tc := range []struct {
		name, prefix string
		byURL        bool
		refuse       string
		listStatus   int
	}{
		{name: "--server goes through this daemon's proxy", prefix: "/api/proxy/prod", listStatus: 200},
		{name: "--url goes to that daemon", byURL: true, listStatus: 200},
		{name: "a refused kill is not reported as killed", prefix: "/api/proxy/prod", listStatus: 200, refuse: "r-cc33"},
		{name: "an unreachable server stops nothing", prefix: "/api/proxy/prod", listStatus: 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := oneRunningSession(t)
			var mu sync.Mutex
			var killed []string
			mux := http.NewServeMux()
			mux.HandleFunc(tc.prefix+"/api/sessions", func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.listStatus)
				_, _ = w.Write([]byte(listing))
			})
			mux.HandleFunc(tc.prefix+"/api/sessions/kill", func(w http.ResponseWriter, r *http.Request) {
				var body struct{ ID string }
				_ = json.NewDecoder(r.Body).Decode(&body)
				if body.ID == tc.refuse {
					http.Error(w, "session not found", http.StatusNotFound)
					return
				}
				mu.Lock()
				killed = append(killed, body.ID)
				mu.Unlock()
			})
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					_, _ = w.Write([]byte(`{"result":"ok"}`))
					return
				}
				http.NotFound(w, r)
			})
			srv := httptest.NewUnstartedServer(mux)
			if !tc.byURL {
				l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(cfg.Server.Port))
				if err != nil {
					t.Skip("port taken: ", err)
				}
				_ = srv.Listener.Close()
				srv.Listener = l
			}
			srv.Start()
			defer srv.Close()

			file := filepath.Join(t.TempDir(), "config.yaml")
			yaml := "data_dir: " + cfg.DataDir + "\nserver:\n  host: 127.0.0.1\n  port: " + strconv.Itoa(cfg.Server.Port) + "\n"
			if err := os.WriteFile(file, []byte(yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			oldPath, oldName, oldURL := cfgPath, serverName, serverURL
			t.Cleanup(func() { cfgPath, serverName, serverURL = oldPath, oldName, oldURL })
			cfgPath, serverName, serverURL = file, "prod", ""
			if tc.byURL {
				serverName, serverURL = "", srv.URL
			}
			local := tmuxSnapshot(t, cfg.DataDir, 0)

			cmd := newSessionCmd()
			cmd.SetArgs([]string{"stop-all"})
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			var runErr error
			out := captureStdout(t, func() { runErr = cmd.Execute() })

			mu.Lock()
			defer mu.Unlock()
			want := []string{"r-bb22", "r-cc33"}
			switch {
			case tc.listStatus != 200:
				want = nil
			case tc.refuse != "":
				want = []string{"r-bb22"}
			}
			if !slices.Equal(killed, want) {
				t.Errorf("target daemon was asked to kill %q, want %q\n%s", killed, want, out)
			}
			if failed := tc.listStatus != 200 || tc.refuse != ""; (runErr != nil) != failed {
				t.Errorf("error = %v, want an error: %v", runErr, failed)
			}
			if strings.Contains(out, "aa11") {
				t.Errorf("this host's session was reported:\n%s", out)
			}
			if got := strings.Count(out, "Killed session"); got != len(want) {
				t.Errorf("printed %d \"Killed session\", want %d:\n%s", got, len(want), out)
			}
			if entries, _ := os.ReadDir(local); len(entries) != 0 {
				t.Error("this host's tmux pane was closed")
			}
			if got := stateIn(t, cfg.DataDir, "h-aa11"); got != session.StateRunning {
				t.Errorf("this host's session record became %q", got)
			}
		})
	}
}
