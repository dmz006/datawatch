package autonomous

import (
	"context"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/pipeline"
)

// What a pi-prompt worker that finished cleanly leaves in its output: the
// launch command ends in a shell that stays alive, so the pane reads as "no
// agent process" although the work is done.
const piFinishedOutput = "worker said hello\nDATAWATCH_COMPLETE: pi done\nuser@host:~/p$ "

// downPRD stores a running Automaton with one task in the given state, linked
// to session sess-w, and wires the daemon hooks boot recovery reads.
func downPRD(t *testing.T, status TaskStatus, alive bool, outputs map[string]string) (*Manager, *PRD, *[]string) {
	t.Helper()
	dir := t.TempDir()
	m, err := NewManager(dir, DefaultConfig(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	prd, _ := m.CreatePRD("spec", dir, "", "", "")
	_ = m.Store().SetStories(prd.ID, []Story{{Title: "story", Tasks: []Task{
		{Title: "task", Status: status, SessionID: "sess-w"},
	}}})
	prd, _ = m.Store().GetPRD(prd.ID)
	prd.Status = PRDRunning
	_ = m.Store().SavePRD(prd)
	prd, _ = m.Store().GetPRD(prd.ID)
	killed := &[]string{}
	m.SetSessionAliveFn(func(id string) bool { return alive && id == "sess-w" })
	m.SetSessionAgentStartedFn(func(string) bool { return false })
	m.SetSessionKillerFn(func(id, _, _ string) error { *killed = append(*killed, id); return nil })
	m.SetSessionOutputFn(func(id string) (string, bool) {
		out, ok := outputs[id]
		return out, ok
	})
	return m, prd, killed
}

var bootPasses = map[string]func(*Manager, *PRD){
	"resume":    func(m *Manager, p *PRD) { m.resetInProgressTasksForResume(p) },
	"reconcile": func(m *Manager, _ *PRD) { m.reconcileStuckTasks() },
}

// A worker that finished while the daemon was down goes to its checks. It is
// not run again, and the completion line does not complete the task.
func TestBootFinishedWhileDownGoesToChecks(t *testing.T) {
	for passName, pass := range bootPasses {
		for _, status := range []TaskStatus{TaskInProgress, TaskVerifying} {
			for shell, alive := range map[string]bool{"live shell": true, "ended": false} {
				// The reconcile pass leaves a live in_progress session alone.
				want := TaskVerifying
				if passName == "reconcile" && alive && status == TaskInProgress {
					want = TaskInProgress
				}
				t.Run(passName+"/"+string(status)+"/"+shell, func(t *testing.T) {
					m, prd, killed := downPRD(t, status, alive, map[string]string{"sess-w": piFinishedOutput})
					pass(m, prd)
					task := &prd.Story[0].Tasks[0]
					if task.Status != want || task.SessionID != "sess-w" || len(*killed) != 0 {
						t.Errorf("status=%s session=%q killed=%v; want %s on sess-w, nothing killed", task.Status, task.SessionID, *killed, want)
					}
					if task.Verification != nil || task.CompletedAt != nil {
						t.Errorf("a completion line must not complete the task: verification=%v completed=%v", task.Verification, task.CompletedAt)
					}
				})
			}
		}
	}
}

// After boot recovery the executor runs the checks once and starts no worker.
func TestBootFinishedWhileDownIsVerifiedNotRespawned(t *testing.T) {
	for _, status := range []TaskStatus{TaskInProgress, TaskVerifying} {
		t.Run(string(status), func(t *testing.T) {
			m, prd, _ := downPRD(t, status, true, map[string]string{"sess-w": piFinishedOutput})
			m.resetInProgressTasksForResume(prd)
			spawns, verifies := 0, 0
			spawn := func(context.Context, SpawnRequest) (SpawnResult, error) {
				spawns++
				return SpawnResult{SessionID: "sess-new"}, nil
			}
			verify := func(context.Context, *PRD, *Task) (VerificationResult, error) {
				verifies++
				return VerificationResult{OK: true}, nil
			}
			if err := m.executeOne(context.Background(), prd, &prd.Story[0].Tasks[0], spawn, verify, 0, pipeline.QualityGateConfig{}, nil); err != nil {
				t.Fatalf("executeOne: %v", err)
			}
			if spawns != 0 || verifies != 1 {
				t.Errorf("worker starts=%d checker runs=%d, want 0 and 1", spawns, verifies)
			}
		})
	}
}

// An ended session whose output holds only the typed command or the
// instruction template did not finish either.
func TestBootEndedWithoutACompletionLineIsRequeued(t *testing.T) {
	for name, out := range map[string]string{
		"echoed pi-prompt command": "$ cd '/p' && { pi --print x; } | tee o; echo '\rDATAWATCH_COMPLETE: pi done'\n",
		"instruction template":     "DATAWATCH_COMPLETE: <one-line plain-text summary>\n",
	} {
		for passName, pass := range bootPasses {
			t.Run(name+"/"+passName, func(t *testing.T) {
				m, prd, _ := downPRD(t, TaskInProgress, false, map[string]string{"sess-w": out})
				pass(m, prd)
				if got := prd.Story[0].Tasks[0].Status; got != TaskPending {
					t.Errorf("status=%s, want pending", got)
				}
			})
		}
	}
}

// A live bare shell whose output does not prove finished work stays a launch
// that never started: ended and requeued.
func TestBootUnfinishedWorkerIsNotReadAsFinished(t *testing.T) {
	cases := map[string]map[string]string{
		"no completion line": {"sess-w": "worker tick 1\nuser@host:~/p$ "},
		"pi failed":          {"sess-w": "DATAWATCH_PI_FAILED: pi exited with status 1 (model x/y)\n"},
		// The typed command, wrapped so the last piece starts with the marker.
		"echoed pi-prompt command": {"sess-w": "$ cd '/p' && { pi --print x; } | tee o; echo '\rDATAWATCH_COMPLETE: pi done'\n"},
		"echoed claude command":    {"sess-w": "$ cd /p && claude --add-dir /p; echo '\rDATAWATCH_COMPLETE: claude done'\n"},
		"instruction template":     {"sess-w": "DATAWATCH_COMPLETE: <one-line plain-text summary>\n"},
		// Claude Code's launch command prints this whenever claude leaves,
		// also when it never got the task.
		"claude launcher exit line": {"sess-w": "DATAWATCH_COMPLETE: claude done\nuser@host:~/p$ "},
		"an earlier session's line": {"sess-old": piFinishedOutput, "sess-w": "user@host:~/p$ "},
	}
	for name, outputs := range cases {
		for passName, pass := range bootPasses {
			for _, status := range []TaskStatus{TaskInProgress, TaskVerifying} {
				if passName == "reconcile" && status == TaskInProgress {
					continue // this pass leaves a live in_progress session alone
				}
				t.Run(name+"/"+passName+"/"+string(status), func(t *testing.T) {
					m, prd, _ := downPRD(t, status, true, outputs)
					pass(m, prd)
					task := &prd.Story[0].Tasks[0]
					if task.Status != TaskPending {
						t.Errorf("status=%s, want pending (the worker did not finish)", task.Status)
					}
				})
			}
		}
	}
}

// Owner restart rule, howto/restart-with-work-running.md "A worker whose terminal was lost": the
// task pauses for review with one alert; it is not run again, verified or completed.
func TestBootWorkerWhoseTerminalWasLostIsPaused(t *testing.T) {
	for passName, pass := range bootPasses {
		for _, status := range []TaskStatus{TaskInProgress, TaskVerifying} {
			t.Run(passName+"/"+string(status), func(t *testing.T) {
				m, prd, killed := downPRD(t, status, false, map[string]string{"sess-w": "worker tick 1\n"})
				m.SetSessionLostFn(func(id string) (bool, error) { return false, WorkerTerminalLostError(id) })
				var alerts []string
				m.SetAlertSink(func(_, title, body string) string { alerts = append(alerts, title+": "+body); return "" })
				pass(m, prd)
				task := &prd.Story[0].Tasks[0]
				assertPausedForLostTerminal(t, task, alerts)
				if len(*killed) != 0 {
					t.Errorf("killed=%v", *killed)
				}
				spawns, verifies := runOnce(t, m, prd, nil)
				if spawns != 0 || verifies != 0 {
					t.Errorf("worker starts=%d checker runs=%d, want none", spawns, verifies)
				}
			})
		}
	}
}

// The same rule: nothing was provably done only when the task was never typed; that task is run
// again, and the Automaton's decisions say so.
func TestBootWorkerLostBeforeItsTaskWasTypedIsRunAgainAndSaysSo(t *testing.T) {
	for passName, pass := range bootPasses {
		t.Run(passName, func(t *testing.T) {
			m, prd, _ := downPRD(t, TaskVerifying, false, nil)
			m.SetSessionLostFn(func(id string) (bool, error) {
				return false, LaunchFailureErrorWithReason(id, "claude-code", "failed", "nothing was typed, so nothing was done")
			})
			pass(m, prd)
			got, _ := m.Store().GetPRD(prd.ID)
			if st := got.Story[0].Tasks[0].Status; st != TaskPending {
				t.Fatalf("status=%s, want pending", st)
			}
			said := 0
			for _, d := range got.Decisions {
				if d.Kind == lostWorkerRerunDecisionKind && strings.Contains(d.Note, "run again") && strings.Contains(d.Note, "nothing was done") {
					said++
				}
			}
			if said != 1 {
				t.Errorf("decisions saying why it runs again = %d: %+v", said, got.Decisions)
			}
		})
	}
}

// The same section: a worker that had shown it was done (its finish signal, say) before the
// terminal went is checked as one that finished while datawatch was down, not run again.
func TestBootWorkerThatFinishedBeforeItsTerminalWasLostIsOnlyChecked(t *testing.T) {
	for passName, pass := range bootPasses {
		for _, status := range []TaskStatus{TaskInProgress, TaskVerifying} {
			t.Run(passName+"/"+string(status), func(t *testing.T) {
				m, prd, killed := downPRD(t, status, false, map[string]string{"sess-w": "worker tick 1\n"})
				m.SetSessionLostFn(func(string) (bool, error) { return true, nil })
				pass(m, prd)
				task := &prd.Story[0].Tasks[0]
				if task.Status != TaskVerifying || task.SessionID != "sess-w" || len(*killed) != 0 {
					t.Fatalf("status=%s session=%q killed=%v, want kept for its checks", task.Status, task.SessionID, *killed)
				}
				spawns, verifies := runOnce(t, m, prd, nil)
				if spawns != 0 || verifies != 1 || task.Status != TaskCompleted {
					t.Errorf("worker starts=%d checker runs=%d status=%s, want 0, 1, completed", spawns, verifies, task.Status)
				}
			})
		}
	}
}

// The same rule while datawatch runs: the worker wait reports the lost terminal, for a fresh worker
// and for one adopted after a restart. Retry budget is left and still nothing starts.
func TestAWorkerThatLosesItsTerminalPausesItsTask(t *testing.T) {
	for name, adopted := range map[string]bool{"fresh worker": false, "adopted worker": true} {
		t.Run(name, func(t *testing.T) {
			status := TaskPending
			if adopted {
				status = TaskInProgress
			}
			m, prd, _ := downPRD(t, status, adopted, nil)
			if !adopted {
				prd.Story[0].Tasks[0].SessionID = ""
			}
			m.SetSessionAgentStartedFn(func(string) bool { return true })
			m.SetSessionWaitFn(func(_ context.Context, w AdoptedWait) error { return WorkerTerminalLostError(w.SessionID) })
			var alerts []string
			m.SetAlertSink(func(_, title, body string) string { alerts = append(alerts, title+": "+body); return "" })
			if adopted {
				m.resetInProgressTasksForResume(prd)
			}
			spawns, verifies := 0, 0
			spawn := func(context.Context, SpawnRequest) (SpawnResult, error) {
				spawns++
				return SpawnResult{SessionID: "sess-w"}, nil
			}
			verify := func(context.Context, *PRD, *Task) (VerificationResult, error) {
				verifies++
				return VerificationResult{}, WorkerTerminalLostError("sess-w")
			}
			task := &prd.Story[0].Tasks[0]
			if err := m.executeOne(context.Background(), prd, task, spawn, verify, 3, pipeline.QualityGateConfig{}, nil); err != nil {
				t.Fatalf("executeOne: %v", err)
			}
			wantSpawns, wantVerifies := 1, 1
			if adopted {
				wantSpawns, wantVerifies = 0, 0
			}
			if spawns != wantSpawns || verifies != wantVerifies {
				t.Errorf("worker starts=%d worker waits=%d, want %d and %d", spawns, verifies, wantSpawns, wantVerifies)
			}
			assertPausedForLostTerminal(t, task, alerts)
			if len(task.Attempts) != 1 || task.EscalationFailures != 0 {
				t.Errorf("attempts=%d counted failures=%d, want the attempt recorded and not counted", len(task.Attempts), task.EscalationFailures)
			}
			if _, err := m.ResolveTaskReview(prd.ID, task.ID, ReviewResolution{Action: "retry"}, "operator"); err != nil {
				t.Fatalf("retry after review: %v", err)
			}
		})
	}
}

func runOnce(t *testing.T, m *Manager, prd *PRD, verifyErr error) (spawns, verifies int) {
	t.Helper()
	for _, task := range flattenTasks(prd) {
		spawn := func(context.Context, SpawnRequest) (SpawnResult, error) {
			spawns++
			return SpawnResult{SessionID: "sess-new"}, nil
		}
		verify := func(context.Context, *PRD, *Task) (VerificationResult, error) {
			verifies++
			return VerificationResult{OK: true}, verifyErr
		}
		if err := m.executeOne(context.Background(), prd, task, spawn, verify, 0, pipeline.QualityGateConfig{}, nil); err != nil {
			t.Fatalf("executeOne: %v", err)
		}
	}
	return spawns, verifies
}

func assertPausedForLostTerminal(t *testing.T, task *Task, alerts []string) {
	t.Helper()
	if task.Status != TaskReviewNeeded || task.SessionID != "sess-w" || task.CompletedAt != nil || task.Verification != nil {
		t.Errorf("status=%s session=%q completed=%v verification=%v, want held for review on sess-w", task.Status, task.SessionID, task.CompletedAt, task.Verification)
	}
	if !strings.Contains(task.Error, "terminal was lost") {
		t.Errorf("task does not say why: %q", task.Error)
	}
	if len(alerts) != 1 || !strings.Contains(alerts[0], "lost its terminal") || !strings.Contains(alerts[0], "sess-w") {
		t.Errorf("alerts = %q, want one naming the session", alerts)
	}
}
