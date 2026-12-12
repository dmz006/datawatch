package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
)

// 05-F032: a verdict is applied at daemon start through wireVerifierResume's hooks. Stand-in for runStart's own call,
// which the restart matrix row verify-session (scripts/restart-matrix/states-session.sh) covers.
func TestWiredVerifierHooksApplyAVerdictWhenTheManagerStarts(t *testing.T) {
	for name, alive := range map[string]bool{"verifier ended": false, "verifier still running": true} {
		t.Run(name, func(t *testing.T) {
			useRunCapFastPoll(t)
			mux := http.NewServeMux()
			mux.HandleFunc("/api/sessions/st-verify", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, `{"id":"st-verify","state":"running"}`)
			})
			mux.HandleFunc("/api/sessions/kill", func(http.ResponseWriter, *http.Request) {})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			pointLoopbackAt(t, srv.URL)

			// The manager loop may still write after Stop, so a failed removal here is not the test's result.
			dataDir, err := os.MkdirTemp("", "verifier-resume-*")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dataDir) })
			projectDir := t.TempDir()
			amgr, err := autonomouspkg.NewManager(dataDir, autonomouspkg.Config{Enabled: true}, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(amgr.Stop)
			prd, err := amgr.CreatePRD("spec", projectDir, "", "", "")
			if err != nil {
				t.Fatal(err)
			}
			started := time.Now().Add(-time.Hour)
			if err := amgr.Store().SetStories(prd.ID, []autonomouspkg.Story{{Title: "s", Tasks: []autonomouspkg.Task{{
				Title: "t", Status: autonomouspkg.TaskVerifying, SessionID: "worker-dead",
				VerifierSessionID: "st-verify", StartedAt: &started,
			}}}}); err != nil {
				t.Fatal(err)
			}
			got, _ := amgr.Store().GetPRD(prd.ID)
			got.Status = autonomouspkg.PRDRunning
			if err := amgr.Store().SavePRD(got); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(projectDir, verifierOutputName(got.Story[0].Tasks[0].ID, "0123456789abcdef")), []byte(`{"ok":true,"summary":"fine"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			amgr.SetSessionAliveFn(func(id string) bool { return alive && id == "st-verify" })

			wireVerifierResume(amgr, &config.Config{DataDir: dataDir})
			amgr.Start(context.Background())

			for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				snap, _ := amgr.Store().SnapshotPRD(prd.ID)
				if snap.Story[0].Tasks[0].Status == autonomouspkg.TaskCompleted {
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("task is %q, want completed by the saved verdict", snap.Story[0].Tasks[0].Status)
				}
			}
		})
	}
}
