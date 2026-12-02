package autonomous

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dmz006/datawatch/internal/pipeline"
)

func TestAGateCommandCutOffByARestartRunsAgainAndTheTaskSaysSo(t *testing.T) {
	cfg := gatesConfig()
	cfg.GateDisagreement = "block"
	cfg.DefaultQualityGates = pipeline.QualityGateConfig{Enabled: true, TestCommand: "run-tests"}
	r := newGatesRig(t, cfg, t.TempDir())
	r.wire = func(m *Manager) { m.SetProjectRoots(func() []string { return []string{filepath.Dir(r.project)} }) }
	clean := pipeline.TestResult{PassCount: 2, TestsFound: 2}
	var gateMu sync.Mutex
	var first *Manager
	var next []pipeline.TestResult
	var afterRestart int
	restarted := false
	old := runQualityGateTests
	t.Cleanup(func() { runQualityGateTests = old })
	runQualityGateTests = func(string, string, int, []string) pipeline.TestResult {
		gateMu.Lock()
		defer gateMu.Unlock()
		if restarted {
			afterRestart++
		}
		if len(next) > 0 {
			res := next[0]
			next = next[1:]
			return res
		}
		if first != nil {
			siblingSaveAndKill(r, first)
			first = nil
		}
		return clean
	}
	next = []pipeline.TestResult{clean}
	r.run(func(m *Manager, _ *PRD) {
		gateMu.Lock()
		first = m
		gateMu.Unlock()
	})
	gateMu.Lock()
	restarted = true
	next = []pipeline.TestResult{clean}
	gateMu.Unlock()
	tk := r.restart()
	if tk.Status != TaskCompleted {
		t.Errorf("task = %s %q, want completed after the gate ran again", tk.Status, tk.Error)
	}
	gateMu.Lock()
	ran := afterRestart
	gateMu.Unlock()
	if ran == 0 {
		t.Error("the quality-gate test command did not run again after the restart")
	}
	said := false
	for _, h := range tk.History {
		if strings.Contains(h.Note, "ran again after a restart") {
			said = true
		}
	}
	if !said {
		t.Errorf("task history %+v does not say the gate command ran again after a restart", tk.History)
	}
}
