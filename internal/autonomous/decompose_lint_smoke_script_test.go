package autonomous

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// TestSmokeRuleBlocksWhenProjectHasSmokeScript runs the real decompose-time
// plan-lint path on a project folder that DOES have scripts/release-smoke.sh,
// and a plan with no smoke task. The finding must block: a project with a
// smoke script still owes its plan a smoke test. Changing
// projectHasNoSmokeScript so that it reports true for a present script makes
// this test fail.
func TestSmokeRuleBlocksWhenProjectHasSmokeScript(t *testing.T) {
	cfg := DefaultConfig()
	cfg.DecomposeLint = config.DecomposeLintConfig{
		Mode:       config.DecomposeLintModeShadow,
		MaxRetries: config.DefaultDecomposeLintMaxRetries,
	}
	projectDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(projectDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "scripts", "release-smoke.sh"), []byte("#!/usr/bin/env bash\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	planJSON := `{"title":"Ship it","stories":[{"title":"S","tasks":[{"title":"Add handler","spec":"Add the handler","files":["internal/foo/a.go"],"verification_script":".datawatch/verify/hook-note.sh"}]}]}`
	m, err := NewManager(t.TempDir(), cfg, func(req DecomposeRequest) (string, error) {
		return planJSON, nil
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	prd, _ := m.CreatePRD("decompose the ship-it feature", projectDir, "", "", "")

	updated, err := m.Decompose(prd.ID)
	if err != nil {
		t.Fatalf("Decompose: %v", err)
	}
	if updated.DecomposeLint == nil {
		t.Fatal("PRD.DecomposeLint is nil, want the recorded pass")
	}
	f, ok := lintHookFindingRule(updated.DecomposeLint.Findings, "smoke_task_required")
	if !ok {
		t.Fatalf("record findings = %+v, want the smoke_task_required finding", updated.DecomposeLint.Findings)
	}
	if f.Severity != config.DecomposeLintSeverityBlock {
		t.Fatalf("finding severity = %q (finding %+v), want block — a project folder that has scripts/release-smoke.sh must block a plan with no smoke task", f.Severity, f)
	}
}
