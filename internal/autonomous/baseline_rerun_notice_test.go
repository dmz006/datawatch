package autonomous

// The quality-gate baseline for a task's own project dir is captured lazily,
// at the gate check, and kept only in the process's memory. A restart that
// cuts that capture off owes the gate check again, so the baseline runs
// again — and the task's history says so, the way it does for the gate's
// test command. A normal first run, and a baseline that finished in this
// same process, say nothing.

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dmz006/datawatch/internal/pipeline"
)

func TestABaselineCommandCutOffByARestartRunsAgainAndTheTaskSaysSo(t *testing.T) {
	cfg := gatesConfig()
	cfg.GateDisagreement = "block"
	cfg.DefaultQualityGates = pipeline.QualityGateConfig{Enabled: true, TestCommand: "run-tests"}
	r := newGatesRig(t, cfg, t.TempDir())
	// The confirming run executes only under an allowed project root.
	r.wire = func(m *Manager) { m.SetProjectRoots(func() []string { return []string{filepath.Dir(r.project)} }) }
	// The task's own project dir: the gate has to capture its baseline
	// lazily, because the PRD-level baseline is the PRD's dir's.
	taskdir := filepath.Join(r.project, "sub")
	clean := pipeline.TestResult{PassCount: 2, TestsFound: 2}
	var gateMu sync.Mutex
	var first *Manager
	taskdirRuns := 0 // test-command runs in the task's dir, both daemons together
	old := runQualityGateTests
	t.Cleanup(func() { runQualityGateTests = old })
	runQualityGateTests = func(_ string, dir string, _ int, _ []string) pipeline.TestResult {
		gateMu.Lock()
		defer gateMu.Unlock()
		if dir == taskdir {
			taskdirRuns++
			if first != nil {
				// Cut the daemon off while the task's baseline capture runs:
				// captured lazily, at the gate check, kept in memory only.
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
	afterFirst := taskdirRuns
	gateMu.Unlock()
	if afterFirst != 2 {
		t.Fatalf("the first daemon ran %d test command(s) in the task's dir; want the baseline capture and the confirming run", afterFirst)
	}
	tk := r.restart()
	gateMu.Lock()
	afterSecond := taskdirRuns
	gateMu.Unlock()
	if afterSecond != 4 {
		t.Fatalf("after the restart %d test command(s) ran in the task's dir; want the baseline to have run again with the confirming run", afterSecond)
	}
	if tk.Status != TaskCompleted {
		t.Fatalf("task after restart: status %q error %q", tk.Status, tk.Error)
	}
	// The worker and the verifier did not run again — only the owed baseline
	// and gate did.
	r.counts(t, 0, 0, nil)
	said := 0
	for _, h := range tk.History {
		if strings.Contains(h.Note, "ran again after a restart") {
			said++
		}
	}
	if said != 1 {
		t.Fatalf("the task said so %d time(s); want exactly one history note about the rerun", said)
	}
}
