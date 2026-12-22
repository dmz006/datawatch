package main

import (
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

func verifierResumeFixture(t *testing.T) (*autonomouspkg.Manager, *config.Config, string, string, string) {
	t.Helper()
	dataDir, projectDir := t.TempDir(), t.TempDir()
	amgr, err := autonomouspkg.NewManager(dataDir, autonomouspkg.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(amgr.Stop)
	prd, err := amgr.CreatePRD("spec", projectDir, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now().Add(-time.Hour)
	err = amgr.Store().SetStories(prd.ID, []autonomouspkg.Story{{Title: "s", Tasks: []autonomouspkg.Task{{
		Title: "t", Status: autonomouspkg.TaskVerifying, SessionID: "worker-dead",
		VerifierSessionID: "st-verify", StartedAt: &started,
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := amgr.Store().GetPRD(prd.ID)
	return amgr, &config.Config{DataDir: dataDir}, projectDir, prd.ID, got.Story[0].Tasks[0].ID
}

// 05-F032: the reader returns the persisted verdict (see verifier_resume_boot_test.go).
func TestVerifierResumeReaderReturnsTheVerdictOfTheCurrentRunOnly(t *testing.T) {
	amgr, _, dir, prdID, taskID := verifierResumeFixture(t)
	if _, ok := readPersistedVerifierVerdict(amgr, prdID, taskID); ok {
		t.Fatal("no verdict file, yet the reader returned a verdict")
	}
	file := filepath.Join(dir, ".verify-output-"+taskID+"-0123456789abcdef.json")
	if err := os.WriteFile(file, []byte(`{"ok":true,"summary":"fine"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, time.Now().Add(-2*time.Hour), time.Now().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, ok := readPersistedVerifierVerdict(amgr, prdID, taskID); ok {
		t.Fatal("a verdict older than the task's run was returned")
	}
	if err := os.Chtimes(file, time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
	v, ok := readPersistedVerifierVerdict(amgr, prdID, taskID)
	if !ok || !v.OK || v.Summary != "fine" {
		t.Fatalf("verdict = %+v ok=%v, want the persisted pass", v, ok)
	}
}

// 05-F032: the waiter applies the surviving verifier's verdict (see verifier_resume_boot_test.go).
func TestVerifierResumeWaiterAppliesTheSurvivingSessionsVerdict(t *testing.T) {
	useRunCapFastPoll(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/sessions/st-verify", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"id":"st-verify","state":"running"}`)
	})
	mux.HandleFunc("/api/sessions/kill", func(http.ResponseWriter, *http.Request) {})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	pointLoopbackAt(t, srv.URL)

	amgr, cfg, dir, prdID, taskID := verifierResumeFixture(t)
	file := filepath.Join(dir, ".verify-output-"+taskID+"-0123456789abcdef.json")
	if err := os.WriteFile(file, []byte(`{"ok":true,"summary":"fine"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	reattachVerifierWaiter(amgr, cfg, prdID, taskID, "st-verify")

	got, _ := amgr.Store().GetPRD(prdID)
	task := got.Story[0].Tasks[0]
	if task.Status != autonomouspkg.TaskCompleted || task.Verification == nil || !task.Verification.OK {
		t.Fatalf("task = status %q verification %+v, want completed with the surviving verifier's pass", task.Status, task.Verification)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("the recorded verdict file is still in the project folder (stat error %v)", err)
	}
}

// Source: docs/datawatch-definitions.md, Verifying restart behavior: "uses the verdict it left".
func TestVerifierResumeWaiterKeepsAVerdictItDidNotApply(t *testing.T) {
	useRunCapFastPoll(t)
	amgr, cfg, dir, prdID, taskID := verifierResumeFixture(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/sessions/st-verify", func(w http.ResponseWriter, _ *http.Request) {
		p, _ := amgr.Store().GetPRD(prdID)
		amgr.Store().WithLock(func() { p.Story[0].Tasks[0].Status = autonomouspkg.TaskFailed })
		_, _ = fmt.Fprint(w, `{"id":"st-verify","state":"running"}`)
	})
	mux.HandleFunc("/api/sessions/kill", func(http.ResponseWriter, *http.Request) {})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	pointLoopbackAt(t, srv.URL)
	file := filepath.Join(dir, ".verify-output-"+taskID+"-0123456789abcdef.json")
	if err := os.WriteFile(file, []byte(`{"ok":true,"summary":"fine"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	reattachVerifierWaiter(amgr, cfg, prdID, taskID, "st-verify")

	if _, err := os.Stat(file); err != nil {
		t.Fatalf("a verdict that was not applied was removed: %v", err)
	}
}

// docs/datawatch-definitions.md "Verifying restart behavior": boot uses the verdict the task's own verifier left.
func TestVerifierResumeReaderNeverReturnsAnotherTasksVerdict(t *testing.T) {
	amgr, _, dir, prdID, _ := verifierResumeFixture(t)
	started := time.Now().Add(-time.Hour)
	task := func(id string) autonomouspkg.Task {
		return autonomouspkg.Task{ID: id, Title: id, Status: autonomouspkg.TaskVerifying, StartedAt: &started}
	}
	err := amgr.Store().SetStories(prdID, []autonomouspkg.Story{{Title: "s", Tasks: []autonomouspkg.Task{task("task-a"), task("task-a-test")}}})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, ".verify-output-task-a-test-0123456789abcdef.json")
	if err := os.WriteFile(file, []byte(`{"ok":true,"summary":"verdict of task-a-test"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if v, ok := readPersistedVerifierVerdict(amgr, prdID, "task-a"); ok {
		t.Fatalf("task-a was given a verdict it never got: ok=%v summary=%q", v.OK, v.Summary)
	}
	if _, ok := readPersistedVerifierVerdict(amgr, prdID, "task-a-test"); !ok {
		t.Fatal("task-a-test was not given its own verdict")
	}
}
