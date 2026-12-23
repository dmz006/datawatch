package main

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/server"
)

// Source: docs/howto/packs.md, "Pack inputs — the three levels": when a daemon-run standard task is created, the resolved inputs are stored on the task as pack_inputs.
func TestDaemonWiresPackInputValuesIntoTheAutomataManager(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{DataDir: dir}
	srv := server.New(&cfg.Server, cfg, "", dir, nil, "test-host", nil)
	if auto, proj, glo := srv.PackInputValues("a1", "/p"); auto != nil || proj != nil || glo != nil {
		t.Fatalf("fresh server levels = %v %v %v, want none", auto, proj, glo)
	}
	raw, err := json.Marshal(map[string]any{
		"global":   map[string]map[string]string{"builtin": {"branch": "global"}},
		"projects": map[string]map[string]map[string]string{},
		"automata": map[string]map[string]map[string]string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "packs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "packs", "inputs.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if auto, proj, glo := srv.PackInputValues("a1", "/p"); auto != nil || proj != nil || glo == nil || glo["branch"] != "global" {
		t.Fatalf("server levels = %v %v %v, want the stored global value only", auto, proj, glo)
	}

	const planJSON = `{"title":"Ship it","stories":[{"title":"S","tasks":[{"title":"Task","spec":"Record the handoff note for the operator","verification_script":".datawatch/verify/wire-note.sh","daemon_run":true}]}]}`
	fn := func(req autonomouspkg.DecomposeRequest) (string, error) { return planJSON, nil }
	taskInputs := func(t *testing.T, m *autonomouspkg.Manager, prdID string) map[string]string {
		t.Helper()
		stored, ok := m.Store().GetPRD(prdID)
		if !ok {
			t.Fatalf("PRD %s not stored", prdID)
		}
		for _, story := range stored.Story {
			for i := range story.Tasks {
				if story.Tasks[i].Title == "Task" {
					return story.Tasks[i].PackInputs
				}
			}
		}
		t.Fatal("the plan's task was not stored")
		return nil
	}

	m, err := autonomouspkg.NewManager(t.TempDir(), autonomouspkg.DefaultConfig(), fn)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	wirePackInputs(m, srv)
	prd, err := m.CreatePRD("record the handoff note", "/p", "", "", "")
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "packs", "inputs.json"), []byte("{ not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	prevLog := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(prevLog)
	if _, err := m.Decompose(prd.ID); err != nil {
		t.Fatalf("Decompose: %v", err)
	}
	if !strings.Contains(logged.String(), "[packs] read stored inputs") {
		t.Fatal("planning did not read the server's stored inputs")
	}
	if got := taskInputs(t, m, prd.ID); got == nil {
		t.Fatal("the daemon-run task carries no pack_inputs, want the manager's reader to have applied the stored values")
	}

	m2, err := autonomouspkg.NewManager(t.TempDir(), autonomouspkg.DefaultConfig(), fn)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	wirePackInputs(m2, nil)
	prd2, err := m2.CreatePRD("record the handoff note", "/p", "", "", "")
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	if _, err := m2.Decompose(prd2.ID); err != nil {
		t.Fatalf("Decompose: %v", err)
	}
	if got := taskInputs(t, m2, prd2.ID); got != nil {
		t.Fatalf("task pack_inputs = %v, want the defaults kept when the daemon wires no server", got)
	}
}
