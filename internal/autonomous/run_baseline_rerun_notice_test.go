package autonomous

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/pipeline"
)

func restartNotes(prd *PRD) (all []string) {
	for _, d := range prd.Decisions {
		if strings.Contains(d.Note, "baseline ran again") {
			all = append(all, d.Note)
		}
	}
	for _, s := range prd.Story {
		for _, tk := range s.Tasks {
			for _, h := range tk.History {
				if strings.Contains(h.Note, "baseline ran again") {
					all = append(all, h.Note)
				}
			}
		}
	}
	return all
}

// bootAfterKill boots as the daemon does: the Automaton is still running and
// the boot-resume pass starts its executor.
func bootAfterKill(r *gatesRig) *PRD {
	r.t.Helper()
	r.mu.Lock()
	dir := r.killed
	r.mu.Unlock()
	m, api := r.manager(dir)
	api.SetExecutors(r.spawn, r.verify)
	pollPRDTerminal(r.t, m, r.prdID, 20*time.Second)
	if err := api.WaitIdle(10 * time.Second); err != nil {
		r.t.Fatal(err)
	}
	prd, _ := m.Store().SnapshotPRD(r.prdID)
	return prd
}

func TestARunBaselineCutOffByARestartRunsAgainAndTheAutomatonSaysSo(t *testing.T) {
	cfg := gatesConfig()
	cfg.DefaultQualityGates = pipeline.QualityGateConfig{Enabled: true, TestCommand: "run-tests"}
	r := newGatesRig(t, cfg, t.TempDir())
	r.wire = func(m *Manager) { m.SetProjectRoots(func() []string { return []string{filepath.Dir(r.project)} }) }
	var gateMu sync.Mutex
	var first *Manager
	runs := 0
	old := runQualityGateTests
	t.Cleanup(func() { runQualityGateTests = old })
	runQualityGateTests = func(string, string, int, []string) pipeline.TestResult {
		gateMu.Lock()
		defer gateMu.Unlock()
		runs++
		if first != nil {
			siblingSaveAndKill(r, first)
			first = nil
		}
		return pipeline.TestResult{PassCount: 2, TestsFound: 2}
	}
	r.run(func(m *Manager, _ *PRD) {
		gateMu.Lock()
		first = m
		gateMu.Unlock()
	})
	gateMu.Lock()
	beforeRestart := runs
	gateMu.Unlock()
	prd := bootAfterKill(r)
	gateMu.Lock()
	afterRestart := runs - beforeRestart
	gateMu.Unlock()
	if afterRestart == 0 || prd.Story[0].Tasks[0].Status != TaskCompleted {
		t.Fatalf("after the restart: %d run(s), task %q", afterRestart, prd.Story[0].Tasks[0].Status)
	}
	notes := restartNotes(prd)
	if len(notes) != 1 || !strings.Contains(notes[0], "run baseline ran again after a restart") {
		t.Fatalf("notes %q, want one saying the run baseline ran again", notes)
	}
	if strings.Contains(notes[0], "its earlier result was") {
		t.Fatalf("the note claims an earlier result, but the cut-off run had none: %q", notes[0])
	}
}

func TestARunWithNoRestartSaysNothingAboutItsBaseline(t *testing.T) {
	cfg := gatesConfig()
	cfg.DefaultQualityGates = pipeline.QualityGateConfig{Enabled: true, TestCommand: "run-tests"}
	r := newGatesRig(t, cfg, t.TempDir())
	r.wire = func(m *Manager) { m.SetProjectRoots(func() []string { return []string{filepath.Dir(r.project)} }) }
	old := runQualityGateTests
	t.Cleanup(func() { runQualityGateTests = old })
	runQualityGateTests = func(string, string, int, []string) pipeline.TestResult {
		return pipeline.TestResult{PassCount: 2, TestsFound: 2}
	}
	r.run(func(m *Manager, _ *PRD) { r.onSpawn = func(int) { siblingSaveAndKill(r, m) } })
	live, _ := r.manager(r.dataDir)
	prd, ok := live.Store().GetPRD(r.prdID)
	if !ok {
		t.Fatal("no Automaton")
	}
	if notes := restartNotes(prd); len(notes) != 0 {
		t.Fatalf("notes without a restart: %q", notes)
	}
}

func TestWithNoQualityGateARestartSaysNothingAboutABaseline(t *testing.T) {
	r := newGatesRig(t, gatesConfig(), t.TempDir(), "check-a")
	r.judge = func(string, int) GuardrailVerdict {
		r.kill()
		return GuardrailVerdict{Outcome: "pass", Summary: "fine"}
	}
	var gateMu sync.Mutex
	runs := 0
	old := runQualityGateTests
	t.Cleanup(func() { runQualityGateTests = old })
	runQualityGateTests = func(string, string, int, []string) pipeline.TestResult {
		gateMu.Lock()
		defer gateMu.Unlock()
		runs++
		return pipeline.TestResult{}
	}
	taskdir := filepath.Join(r.project, "sub")
	r.run(func(_ *Manager, p *PRD) { p.Story[0].Tasks[0].ProjectDir = taskdir })
	prd := r.restartPRD()
	gateMu.Lock()
	defer gateMu.Unlock()
	if runs != 0 {
		t.Fatalf("%d test command(s) ran with no quality gate", runs)
	}
	if notes := restartNotes(prd); len(notes) != 0 {
		t.Fatalf("with no quality gate the history says: %q", notes)
	}
}

func TestACutOffTaskBaselineNoteClaimsNoEarlierResult(t *testing.T) {
	cfg := gatesConfig()
	cfg.DefaultQualityGates = pipeline.QualityGateConfig{Enabled: true, TestCommand: "run-tests"}
	r := newGatesRig(t, cfg, t.TempDir())
	r.wire = func(m *Manager) { m.SetProjectRoots(func() []string { return []string{filepath.Dir(r.project)} }) }
	taskdir := filepath.Join(r.project, "sub")
	var gateMu sync.Mutex
	var first *Manager
	old := runQualityGateTests
	t.Cleanup(func() { runQualityGateTests = old })
	runQualityGateTests = func(_ string, dir string, _ int, _ []string) pipeline.TestResult {
		gateMu.Lock()
		defer gateMu.Unlock()
		if dir == taskdir && first != nil {
			siblingSaveAndKill(r, first)
			first = nil
		}
		return pipeline.TestResult{PassCount: 2, TestsFound: 2}
	}
	r.run(func(m *Manager, p *PRD) {
		gateMu.Lock()
		first = m
		gateMu.Unlock()
		p.Story[0].Tasks[0].ProjectDir = taskdir
	})
	prd := r.restartPRD()
	said := 0
	for _, h := range prd.Story[0].Tasks[0].History {
		if strings.Contains(h.Note, "quality-gate baseline ran again") {
			said++
			if strings.Contains(h.Note, "its earlier result was") {
				t.Fatalf("the note claims an earlier result, but the cut-off run had none: %q", h.Note)
			}
		}
	}
	if said != 1 {
		t.Fatalf("the task said so %d time(s), want one", said)
	}
}
