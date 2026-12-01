package autonomous

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dmz006/datawatch/internal/pipeline"
)

func baselineRerunNotes(tk Task) int {
	said := 0
	for _, h := range tk.History {
		if strings.Contains(h.Note, "quality-gate baseline ran again") {
			said++
		}
	}
	return said
}

func TestAFinishedBaselineCutOffLaterByARestartSaysItRanAgainWithoutClaimingACutOff(t *testing.T) {
	cfg := gatesConfig()
	cfg.GateDisagreement = "block"
	cfg.DefaultQualityGates = pipeline.QualityGateConfig{Enabled: true, TestCommand: "run-tests"}
	r := newGatesRig(t, cfg, t.TempDir())
	r.wire = func(m *Manager) { m.SetProjectRoots(func() []string { return []string{filepath.Dir(r.project)} }) }
	taskdir := filepath.Join(r.project, "sub")
	clean := pipeline.TestResult{PassCount: 2, TestsFound: 2}
	var gateMu sync.Mutex
	var first *Manager
	taskdirRuns := 0
	old := runQualityGateTests
	t.Cleanup(func() { runQualityGateTests = old })
	runQualityGateTests = func(_ string, dir string, _ int, _ []string) pipeline.TestResult {
		gateMu.Lock()
		defer gateMu.Unlock()
		if dir == taskdir {
			taskdirRuns++
			if first != nil && taskdirRuns == 2 {
				siblingSaveAndKill(r, first)
				first = nil
			}
		}
		return clean
	}
	r.run(func(m *Manager, p *PRD) {
		gateMu.Lock()
		first = m
		gateMu.Unlock()
		p.Story[0].Tasks[0].ProjectDir = taskdir
	})
	gateMu.Lock()
	beforeRestart := taskdirRuns
	gateMu.Unlock()
	tk := r.restart()
	if tk.Status != TaskCompleted {
		t.Fatalf("task after restart: status %q error %q", tk.Status, tk.Error)
	}
	gateMu.Lock()
	afterRestart := taskdirRuns - beforeRestart
	gateMu.Unlock()
	if afterRestart != 2 {
		t.Fatalf("after the restart %d test command(s) ran in the task's dir; want the baseline and the gate run again", afterRestart)
	}
	if n := baselineRerunNotes(tk); n != 1 {
		t.Fatalf("the task said the baseline ran again %d time(s); want exactly one note", n)
	}
	for _, h := range tk.History {
		if strings.Contains(h.Note, "cut off") && strings.Contains(h.Note, "baseline") {
			t.Fatalf("the note claims the baseline was cut off, but its run had finished: %q", h.Note)
		}
	}
}

func TestASavedBaselineResultGetsNoRestartNoteAndIsNotRunAgain(t *testing.T) {
	cfg := gatesConfig()
	cfg.GateDisagreement = "block"
	cfg.DefaultQualityGates = pipeline.QualityGateConfig{Enabled: true, TestCommand: "run-tests"}
	r := newGatesRig(t, cfg, t.TempDir())
	r.wire = func(m *Manager) { m.SetProjectRoots(func() []string { return []string{filepath.Dir(r.project)} }) }
	taskdir := filepath.Join(r.project, "sub")
	clean := pipeline.TestResult{PassCount: 2, TestsFound: 2}
	var gateMu sync.Mutex
	var first *Manager
	taskdirRuns := 0
	old := runQualityGateTests
	t.Cleanup(func() { runQualityGateTests = old })
	runQualityGateTests = func(_ string, dir string, _ int, _ []string) pipeline.TestResult {
		gateMu.Lock()
		defer gateMu.Unlock()
		if dir == taskdir {
			taskdirRuns++
			if first != nil && taskdirRuns == 3 {
				siblingSaveAndKill(r, first)
				first = nil
			}
		}
		return clean
	}
	r.run(func(m *Manager, p *PRD) {
		gateMu.Lock()
		first = m
		gateMu.Unlock()
		p.Story[0].Tasks = append(p.Story[0].Tasks, Task{Title: "U", Spec: "do it too"})
		for i := range p.Story[0].Tasks {
			p.Story[0].Tasks[i].ProjectDir = taskdir
		}
	})
	gateMu.Lock()
	beforeRestart := taskdirRuns
	gateMu.Unlock()
	prd := r.restartPRD()
	for i := range prd.Story[0].Tasks {
		if prd.Story[0].Tasks[i].Status != TaskCompleted {
			t.Fatalf("task %d after restart: status %q error %q", i, prd.Story[0].Tasks[i].Status, prd.Story[0].Tasks[i].Error)
		}
		if n := baselineRerunNotes(prd.Story[0].Tasks[i]); n != 0 {
			t.Errorf("task %d says the baseline ran again %d time(s); a saved baseline result is not a run", i, n)
		}
	}
	gateMu.Lock()
	afterRestart := taskdirRuns - beforeRestart
	gateMu.Unlock()
	if afterRestart != 1 {
		t.Errorf("after the restart %d test command(s) ran in the task's dir; want only the cut-off gate run", afterRestart)
	}
}
