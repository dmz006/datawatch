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

// plsStoppedHold is a blocked Automaton with a false hold, in a project paused
// the way the daemon's start finds it: the start sweep releases nothing.
func plsStoppedHold(t *testing.T) (*Manager, *API, *PRD, *Task) {
	t.Helper()
	m, prd, task, _, repo := fpfRig(t)
	fpfHold(t, m, prd, task, repo, dscDaemonOnlyRules())
	m.Store().WithLock(func() { prd.Status, prd.BlockedReason = PRDBlocked, "protected path held" })
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatal(err)
	}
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
	return m, api, prd, task
}

func TestPauseLiftSweepsRunsOnAStoppedAutomaton(t *testing.T) {
	_, api, prd, task := plsStoppedHold(t)
	spawned := make(chan string, 8)
	stop := make(chan struct{})
	// Stand-in worker: records the start and holds it open; no session is made.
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
