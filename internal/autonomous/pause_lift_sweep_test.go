// Source for every test here: docs/howto/pause-new-work.md, "When a pause lifts".

package autonomous

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/pause"
)

type plsLogWriter struct{ lines chan string }

func (w plsLogWriter) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("pause lifted:")) {
		select {
		case w.lines <- string(p):
		default:
		}
	}
	return len(p), nil
}

// plsStoppedHold paused the project before the start sweep, so that sweep released nothing.
func plsStoppedHold(t *testing.T) (*Manager, *API, *PRD, *Task) {
	t.Helper()
	m, prd, task, _, repo := fpfRig(t)
	fpfHold(t, m, prd, task, repo, dscDaemonOnlyRules())
	m.Store().WithLock(func() { prd.Status, prd.BlockedReason = PRDBlocked, "protected path held" })
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatal(err)
	}
	api := plsPauseThenLift(t, m, repo)
	return m, api, prd, task
}

// plsPauseThenLift: the start sweep must release nothing while the project is paused.
func plsPauseThenLift(t *testing.T, m *Manager, repo string) *API {
	t.Helper()
	ps, err := pause.Open(t.TempDir()+"/pause.json", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ps.Pause(pause.ScopeProject, repo, "review", "operator"); err != nil {
		t.Fatal(err)
	}
	m.SetPauseGate(ps)
	if got := m.ReleaseFalseProtectedPathHolds(context.Background()); len(got) != 0 {
		t.Fatalf("released during the pause: %v", got)
	}
	if _, err := ps.Resume(pause.ScopeProject, repo, "operator", ""); err != nil {
		t.Fatal(err)
	}
	api := NewAPI(m)
	drainOnCleanup(t, m, api)
	return api
}

func TestPauseLiftSweepsRunsOnAStoppedAutomaton(t *testing.T) {
	_, api, prd, task := plsStoppedHold(t)
	spawned := plsStandInWorker(t, api, prd)
	api.sweepAfterPauseLift()

	select {
	case id := <-spawned:
		if id != task.ID {
			t.Fatalf("started %q, want the released task %q", id, task.ID)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the released task was never started")
	}
}

func TestPauseLiftSweepsWakesALiveExecutor(t *testing.T) {
	m, api, prd, task := plsStoppedHold(t)
	updates := make(chan struct{}, 16)
	m.Subscribe(LifecycleFilter{Kinds: []string{KindPRDUpdated}}, func(LifecycleEvent) {
		select {
		case updates <- struct{}{}:
		default:
		}
	})
	started := false
	api.spawnFn = func(context.Context, SpawnRequest) (SpawnResult, error) {
		started = true
		return SpawnResult{}, errors.New("a second executor")
	}
	api.verify = func(context.Context, *PRD, *Task) (VerificationResult, error) {
		return VerificationResult{OK: true}, nil
	}
	// Stand-in for a live executor: its run slot and its armed wake.
	api.runMu.Lock()
	api.runCancels[prd.ID] = func() {}
	api.runMu.Unlock()
	t.Cleanup(func() { api.releaseRun(prd.ID) })
	api.reviewWake.arm(prd.ID)

	api.sweepAfterPauseLift()

	tk, _ := api.M.Store().GetTask(task.ID)
	if normTaskStatus(tk.Status) != TaskPending {
		t.Fatalf("status = %q, want pending", tk.Status)
	}
	if !api.reviewWake.takePending(prd.ID) {
		t.Fatal("the live executor was not woken")
	}
	if started {
		t.Fatal("a second executor was started")
	}
	select {
	case <-updates:
	case <-time.After(20 * time.Second):
		t.Fatal("no Automaton update was pushed")
	}
}

type plsBlockingGate struct{ open chan struct{} }

func (g plsBlockingGate) Blocked(string) (pause.Block, bool) {
	<-g.open
	return pause.Block{}, false
}

func TestPauseLiftSweepsReturnsBeforeTheSweepEndsAndLogsTheRelease(t *testing.T) {
	m, api, _, task := plsStoppedHold(t)
	gate := plsBlockingGate{open: make(chan struct{})}
	m.SetPauseGate(gate)
	w := plsLogWriter{lines: make(chan string, 4)}
	log.SetOutput(w)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	returned := make(chan struct{})
	go func() {
		api.SweepAfterPauseLift()
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(20 * time.Second):
		close(gate.open)
		t.Fatal("the call waited for the sweep")
	}
	close(gate.open)

	select {
	case line := <-w.lines:
		if !strings.Contains(line, task.ID) {
			t.Fatalf("log does not name the released task: %s", line)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the sweep logged nothing")
	}
}

// plsWantUpdates is the number of Automaton updates for two released holds of
// one Automaton: one from the sweep, one from the run it starts.
const plsWantUpdates = 2

func TestPauseLiftSweepsEmitsOneUpdatePerAutomaton(t *testing.T) {
	m, prd, task, _, repo := fpfRig(t)
	if err := m.Store().SetStories(prd.ID, []Story{{Title: "Story", Tasks: []Task{
		{Title: "Task 1", Spec: "do task 1"}, {Title: "Task 2", Spec: "do task 2"},
	}}}); err != nil {
		t.Fatal(err)
	}
	prd, _ = m.Store().GetPRD(prd.ID)
	task = &prd.Story[0].Tasks[0]
	other := &prd.Story[0].Tasks[1]
	_, base := fpfHold(t, m, prd, task, repo, dscDaemonOnlyRules())
	other.Status = TaskInProgress
	if err := m.Store().SaveTask(other); err != nil {
		t.Fatal(err)
	}
	if err := m.holdForProtectedPaths(prd, other, []string{"AGENT.md"}, base); err != nil {
		t.Fatal(err)
	}
	prd, _ = m.Store().GetPRD(prd.ID)
	m.Store().WithLock(func() { prd.Status, prd.BlockedReason = PRDBlocked, "protected path held" })
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatal(err)
	}
	api := plsPauseThenLift(t, m, repo)
	spawned := plsStandInWorker(t, api, prd)
	updates := make(chan struct{}, 32)
	m.Subscribe(LifecycleFilter{Kinds: []string{KindPRDUpdated}}, func(LifecycleEvent) {
		select {
		case updates <- struct{}{}:
		default:
		}
	})

	api.sweepAfterPauseLift()
	select {
	case <-spawned:
	case <-time.After(20 * time.Second):
		t.Fatal("the released Automaton was never run")
	}
	// The bus hands events to the subscriber asynchronously: count until it is quiet.
	got := 0
	for quiet := time.After(500 * time.Millisecond); ; {
		select {
		case <-updates:
			got++
		case <-quiet:
			if got != plsWantUpdates {
				t.Fatalf("Automaton updates = %d, want %d (one per Automaton)", got, plsWantUpdates)
			}
			return
		}
	}
}

// Stand-in for a real session: a real session start is not tested here.
func plsStandInWorker(t *testing.T, api *API, prd *PRD) chan string {
	t.Helper()
	spawned := make(chan string, 8)
	stop := make(chan struct{})
	api.spawnFn = func(ctx context.Context, req SpawnRequest) (SpawnResult, error) {
		spawned <- req.TaskID
		select {
		case <-ctx.Done():
		case <-stop:
		}
		return SpawnResult{}, errors.New("stand-in worker ended")
	}
	api.verify = func(context.Context, *PRD, *Task) (VerificationResult, error) {
		return VerificationResult{OK: true}, nil
	}
	t.Cleanup(func() {
		_ = api.Cancel(prd.ID)
		close(stop)
	})
	return spawned
}

func TestWakeOrRunLeavesANonRunnableAutomatonAlone(t *testing.T) {
	m, prd, _, _, _ := fpfRig(t)
	m.Store().WithLock(func() { prd.Status = PRDHeld })
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatal(err)
	}
	api := NewAPI(m)
	drainOnCleanup(t, m, api)
	// Without the runnable check, the run would be refused as held and the error returned.
	if err := api.wakeOrRun(prd.ID); err != nil {
		t.Fatalf("wakeOrRun on a held Automaton: %v", err)
	}
}
