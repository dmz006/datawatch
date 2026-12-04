package autonomous

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous/scan"
)

type scriptedRulesGrader struct {
	calls   int
	got     []scan.Finding
	verdict string
	notes   string
}

func (g *scriptedRulesGrader) grade(findings []scan.Finding, _ string) (string, string, error) {
	g.calls++
	g.got = findings
	return g.verdict, g.notes, nil
}

func rulesGraderProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := "import os\nos.system(\"ls\")\n"
	if err := os.WriteFile(filepath.Join(dir, "app.py"), []byte(src), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return dir
}

func rulesGraderManager(t *testing.T, dir string, graderOn bool, g *scriptedRulesGrader) (*Manager, string) {
	t.Helper()
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	sc := scan.DefaultConfig()
	sc.ProjectRules = nil
	sc.RulesGraderEnabled = graderOn
	m.SetScanConfig(sc)
	m.SetScanGrader(g.grade)
	prd, err := m.CreatePRD("spec", dir, "", "", "")
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	return m, prd.ID
}

// docs/config-reference.yaml scan.rules_grader_enabled: "LLM verdict on findings".
func TestRulesGraderOnGradesFindingsOfAScan(t *testing.T) {
	g := &scriptedRulesGrader{verdict: "fail", notes: "scripted verdict"}
	m, id := rulesGraderManager(t, rulesGraderProject(t), true, g)
	r, err := m.RunScan(id)
	if err != nil {
		t.Fatalf("RunScan: %v", err)
	}
	if g.calls != 1 {
		t.Fatalf("grader called %d times with rules_grader_enabled on, want 1", g.calls)
	}
	if len(g.got) == 0 || g.got[0].RuleID != "SAST001" {
		t.Fatalf("grader was not handed the scan's findings: %+v", g.got)
	}
	if r.Verdict != "fail" || r.Notes != "scripted verdict" || r.Pass {
		t.Fatalf("grader verdict not applied to the scan result: %+v", r)
	}
}

// docs/howto/scan-fix-loop.md: a grader that is off is the default; the scan keeps its own verdict.
func TestRulesGraderOffNeverCallsTheGrader(t *testing.T) {
	g := &scriptedRulesGrader{verdict: "pass", notes: "must not appear"}
	m, id := rulesGraderManager(t, rulesGraderProject(t), false, g)
	r, err := m.RunScan(id)
	if err != nil {
		t.Fatalf("RunScan: %v", err)
	}
	if g.calls != 0 {
		t.Fatalf("grader called %d times with rules_grader_enabled off, want 0", g.calls)
	}
	if r.Notes != "" || r.Verdict != "fail" {
		t.Fatalf("scan with the grader off took a grader verdict: %+v", r)
	}
}

// docs/howto/scan-fix-loop.md:50-52: rules_grader_enabled also applies to the scans the loop performs.
func TestRulesGraderGradesTheScanFixLoopsScan(t *testing.T) {
	g := &scriptedRulesGrader{verdict: "fail", notes: "loop scan graded"}
	m, id := rulesGraderManager(t, rulesGraderProject(t), true, g)
	sc := m.ScanConfig()
	sc.FixLoopEnabled = true
	sc.FixLoopMaxRetries = 0
	m.SetScanConfig(sc)
	m.mu.Lock()
	m.fixLoopRun = func(ctx context.Context, childID string) error { return nil }
	m.mu.Unlock()
	rep, err := m.RunScanFixLoop(id)
	if err != nil {
		t.Fatalf("RunScanFixLoop: %v", err)
	}
	if g.calls < 1 {
		t.Fatalf("the fix loop's scan was not graded: grader calls %d", g.calls)
	}
	if rep.LastScan == nil || rep.LastScan.Notes != "loop scan graded" {
		t.Fatalf("loop report does not carry the graded verdict: %+v", rep.LastScan)
	}
}
