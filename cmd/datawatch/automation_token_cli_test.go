package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Recorded decision: datawatch automation sends the API token as sibling commands do. The server is a
// stand-in that accepts anything; the release smoke Automation section is the real run.
func TestAutomationTokenSentThroughAutomationAPI(t *testing.T) {
	verbs := [][]string{
		{"list"},
		{"get", "ab12"},
		{"create", "--name", "arc"},
		{"update", "ab12", "--name", "arc"},
		{"delete", "ab12"},
		{"status"},
		{"return-to-draft", "ab12"},
		{"pause", "ab12"},
		{"resume", "ab12"},
		{"cancel", "ab12", "--cancel-in-flight", "false"},
		{"skip", "ab12", "m1"},
		{"insert", "ab12", "p1", "--reason", "r"},
		{"remove", "ab12", "m1"},
		{"edges", "ab12", "m1", "--on-complete", "m2"},
		{"rename-stage", "ab12", "a", "b"},
		{"approve", "ab12", "m1"},
		{"set-llm", "ab12", "--backend", "x"},
		{"set-verification-llm", "ab12", "--backend", "x"},
		{"set-budget", "ab12", "--clear"},
		{"set-effort-ceiling", "ab12", "docs=low"},
		{"set-decision-assistant", "ab12", "--clear"},
		{"set-max-parallel", "ab12", "--max-parallel", "1"},
		{"set-stage-gate", "ab12", "--stage-gate=true"},
		{"import-graph", "g1"},
	}
	for _, c := range []struct {
		name, env, config, want string
	}{
		{name: "token from config", config: "cfg-token", want: "Bearer cfg-token"},
		{name: "token from environment", env: "env-token", want: "Bearer env-token"},
		{name: "no token"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = append(got, strings.Join(r.Header.Values("Authorization"), ","))
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodGet && r.URL.Path == "/api/automations" {
					_, _ = w.Write([]byte(`[]`))
					return
				}
				_, _ = w.Write([]byte(`{"id":"ab12","name":"arc","status":"draft","version":2,"members":[],"automations":[]}`))
			}))
			t.Cleanup(srv.Close)
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte("server:\n  token: \""+c.config+"\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			oldURL, oldPath := serverURL, cfgPath
			serverURL, cfgPath = srv.URL, path
			t.Cleanup(func() { serverURL, cfgPath = oldURL, oldPath })
			t.Setenv("DATAWATCH_TOKEN", c.env)

			for _, args := range verbs {
				got = nil
				var err error
				captureStdout(t, func() { err = runCmd(t, newAutomationCmd(), args...) })
				if err != nil {
					t.Errorf("%v: %v", args, err)
				}
				if len(got) == 0 {
					t.Errorf("%v: no request reached the daemon", args)
				}
				for _, h := range got {
					if h != c.want {
						t.Errorf("%v: Authorization = %q, want %q", args, h, c.want)
					}
				}
			}
		})
	}
}
