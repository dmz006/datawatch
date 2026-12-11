package autonomous

import (
	"strings"
	"testing"
)

func arrManager(t *testing.T) *Manager {
	t.Helper()
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func arrAutomaton(t *testing.T, m *Manager, status PRDStatus, tasks ...Task) *PRD {
	t.Helper()
	p, err := m.store.CreatePRD("spec", t.TempDir(), "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	p.Status = status
	blockedFixtureReason(p)
	p.Story = []Story{{ID: "s1", Status: StoryFailed, Tasks: tasks}}
	if err := m.store.SavePRD(p); err != nil {
		t.Fatal(err)
	}
	return p
}

func arrTaskStatuses(m *Manager, p *PRD) string {
	var out []string
	m.store.WithLock(func() {
		for _, t := range p.Story[0].Tasks {
			out = append(out, string(t.Status))
		}
	})
	return strings.Join(out, ",")
}

// docs/datawatch-definitions.md "Held Automaton" and "Paused by operator": boot passes leave a held
// Automaton alone, a pause allows no restart; plan rule R6: a reset never lifts a hold or a pause.
func TestAutomaticResetRefusedOnHeld(t *testing.T) {
	failed := func(id string) Task {
		return Task{ID: id, Title: id, Status: TaskFailed, SessionID: "sess-" + id, Error: "killed"}
	}

	t.Run("boot recovery of a failed Automaton held while its sessions are ended", func(t *testing.T) {
		m := arrManager(t)
		p := arrAutomaton(t, m, PRDFailed, failed("a"), failed("b"))
		m.SetSessionKillerFn(func(string, string, string) error {
			_, err := m.Hold(p.ID, HoldRequest{Reason: "wait for the release"}, "operator")
			if err != nil && !strings.Contains(err.Error(), "already held") {
				t.Fatal(err)
			}
			return nil
		})

		if m.resetKilledTasksForResume(p) {
			t.Error("recovery asked for a run of a held Automaton")
		}
		if got := m.lockedStatus(p); got != PRDHeld {
			t.Errorf("status = %s, want it still held", got)
		}
		if got := arrTaskStatuses(m, p); got != "failed,failed" {
			t.Errorf("tasks = %s, want them as they were", got)
		}
	})

	for name, c := range map[string]struct {
		source  *FailureReason
		recover func(*Manager, *PRD) []string
	}{
		"dependency recovery on a paused Automaton": {nil, (*Manager).recoverDependencyDependents},
		"infrastructure recovery on a paused Automaton": {
			&FailureReason{Source: dependencyInfraSource, DependsOnTaskID: "a"}, (*Manager).recoverInfraDependents},
	} {
		t.Run(name, func(t *testing.T) {
			m := arrManager(t)
			p := arrAutomaton(t, m, PRDPaused, Task{ID: "a", Status: TaskCompleted},
				Task{ID: "b", Status: TaskFailed, DependsOn: []string{"a"}, Error: "dependency a failed", FailureReason: c.source})

			if got := c.recover(m, p); len(got) != 0 {
				t.Errorf("reset %v on a paused Automaton", got)
			}
			if got := arrTaskStatuses(m, p); got != "completed,failed" {
				t.Errorf("tasks = %s", got)
			}
			// The run that follows the operator's resume recovers them.
			m.store.WithLock(func() { p.Status = PRDRunning })
			if got := c.recover(m, p); len(got) != 1 {
				t.Errorf("after resume: reset %v, want task b", got)
			}
		})
	}

	for name, reset := range map[string]func(*Manager, string) error{
		"gate repair in a paused project": func(m *Manager, id string) error {
			return m.gateRepairResetRun(id, "a", "")
		},
		"housekeeping repair in a paused project": func(m *Manager, id string) error {
			_, err := m.ResetTaskWithOptions(id, "a", "housekeeping-repair", false, false)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := arrManager(t)
			p := arrAutomaton(t, m, PRDBlocked, failed("a"))
			m.SetPauseGate(mePause{})

			err := reset(m, p.ID)
			if err == nil || !strings.Contains(err.Error(), "test pause") {
				t.Errorf("err = %v, want the pause named", err)
			}
			if got := m.lockedStatus(p); got != PRDBlocked || arrTaskStatuses(m, p) != "failed" {
				t.Errorf("status = %s tasks = %s, want both as they were", got, arrTaskStatuses(m, p))
			}
			if _, err := m.ResetTask(p.ID, "a", operatorActor, false); err != nil {
				t.Errorf("the operator's own reset: %v", err)
			}
		})
	}
}
