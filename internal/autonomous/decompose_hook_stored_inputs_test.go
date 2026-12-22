package autonomous

import (
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// Source: docs/howto/packs.md, "Pack inputs — the three levels": when a daemon-run standard task is created, the resolved inputs are stored on the task as pack_inputs.
func TestPlanHookRecordsStoredInputsWithTheAutomatonID(t *testing.T) {
	const planJSON = `{"title":"Ship it","stories":[{"title":"S","tasks":[{"title":"Task","spec":"Record the handoff note for the operator","verification_script":".datawatch/verify/hook-note.sh","daemon_run":true}]}]}`
	cfg := DefaultConfig()
	cfg.DecomposeLint = config.DecomposeLintConfig{
		Mode:       config.DecomposeLintModeShadow,
		MaxRetries: config.DefaultDecomposeLintMaxRetries,
	}

	taskInputs := func(t *testing.T, m *Manager, prdID string) map[string]string {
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

	fn := func(req DecomposeRequest) (string, error) { return planJSON, nil }

	var asks int
	var askedID, askedDir string
	m, err := NewManager(t.TempDir(), cfg, fn)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	m.SetPackInputsReader(func(automatonID, projectDir string) (map[string]string, map[string]string, map[string]string) {
		asks++
		askedID, askedDir = automatonID, projectDir
		return map[string]string{"branch": "a"}, map[string]string{"branch": "p"}, map[string]string{"branch": "g"}
	})
	prd, err := m.CreatePRD("decompose the ship-it feature", "/p", "", "", "")
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	if _, err := m.Decompose(prd.ID); err != nil {
		t.Fatalf("Decompose: %v (shadow findings must never fail the decompose)", err)
	}
	if asks == 0 || askedID != prd.ID || askedDir != prd.ProjectDir {
		t.Fatalf("reader asks=%d id=%q dir=%q, want at least one ask for %q %q", asks, askedID, askedDir, prd.ID, prd.ProjectDir)
	}
	if got := taskInputs(t, m, prd.ID); got == nil {
		t.Fatal("the daemon-run task carries no pack_inputs, want the stored values applied by the plan hook")
	}

	m2, err := NewManager(t.TempDir(), cfg, fn)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	prd2, err := m2.CreatePRD("decompose the ship-it feature", "/p", "", "", "")
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	if _, err := m2.Decompose(prd2.ID); err != nil {
		t.Fatalf("Decompose: %v", err)
	}
	if got := taskInputs(t, m2, prd2.ID); got != nil {
		t.Fatalf("task pack_inputs = %v, want the defaults kept when no reader is set", got)
	}
}
