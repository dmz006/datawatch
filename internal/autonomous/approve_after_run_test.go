// F-B1: approving an Automaton whose run has already ended must start it again.

package autonomous

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/pause"
)

// runEndedPRD builds an Automaton that really ran: the executor itself ran its
// first task. It then gets a second, pending task and stops at needs_review,
// which Approve accepts. The fake project dir is a real directory so
// boot-resume gates do not park it.
func runEndedPRD(t *testing.T, m *Manager) *PRD {
	t.Helper()
	prd := plannedPRD(t, m, "Done")
	prd.Status = PRDApproved
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatalf("SavePRD: %v", err)
	}
	spawn := func(_ context.Context, req SpawnRequest) (SpawnResult, error) {
		return SpawnResult{SessionID: "first-" + req.TaskID}, nil
	}
	verify := func(context.Context, *PRD, *Task) (VerificationResult, error) {
		return VerificationResult{OK: true}, nil
	}
	if err := m.Run(context.Background(), prd.ID, spawn, verify); err != nil {
		t.Fatalf("first run: %v", err)
	}
	prd, _ = m.Store().GetPRD(prd.ID)
	m.Store().WithLock(func() {
		appendStory(prd, "Next", "still pending")
		prd.Status = PRDNeedsReview
	})
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatalf("SavePRD: %v", err)
	}
	return prd
}

// appendStory adds a second story holding one pending task.
func appendStory(p *PRD, title, spec string) {
	p.Story = append(p.Story, Story{ID: p.ID + "-s2", PRDID: p.ID, Title: "More", Status: StoryPending,
		Tasks: []Task{{ID: p.ID + "-t2", PRDID: p.ID, StoryID: p.ID + "-s2", Title: title, Spec: spec}}})
}

// plannedPRD builds an Automaton with one story of the named tasks, at
// needs_review, that has never run.
func plannedPRD(t *testing.T, m *Manager, titles ...string) *PRD {
	t.Helper()
	proj, err := os.MkdirTemp("", "approve-after-run")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(proj) })
	prd, err := m.CreatePRD("test spec", proj, "opencode", "", EffortNormal)
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	var tasks []Task
	for _, title := range titles {
		tasks = append(tasks, Task{Title: title, Spec: "do " + title})
	}
	if err := m.Store().SetStories(prd.ID, []Story{{Title: "Story", Tasks: tasks}}); err != nil {
		t.Fatalf("SetStories: %v", err)
	}
	prd, _ = m.Store().GetPRD(prd.ID)
	prd.Status = PRDNeedsReview
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatalf("SavePRD: %v", err)
	}
	return prd
}

// TestApproveAfterRunEndedStartsExecutor: approving an Automaton after its run
// ended starts an executor again through the same start path as Run. A held
// Automaton, one under a global or a per-Automaton pause, and an approval made
// while a run is live start nothing. No sleep decides a result: the start is
// synchronous inside Approve, so execWG.Wait settles whether an executor was
// launched.
func TestApproveAfterRunEndedStartsExecutor(t *testing.T) {
	setup := func(t *testing.T) (*Manager, *API, *PRD, *atomic.Int32) {
		t.Helper()
		m, api, spawn, verify := apiFixture(t)
		prd := runEndedPRD(t, m)
		var spawned atomic.Int32
		api.spawnFn = func(ctx context.Context, req SpawnRequest) (SpawnResult, error) {
			spawned.Add(1)
			return spawn(ctx, req)
		}
		api.verify = verify
		return m, api, prd, &spawned
	}
	statusNow := func(m *Manager, id string) PRDStatus {
		p, _ := m.Store().GetPRD(id)
		return statusOf(m, p)
	}

	t.Run("approve after the run ended starts an executor", func(t *testing.T) {
		m, api, prd, spawned := setup(t)
		if _, err := api.Approve(prd.ID, "operator", ""); err != nil {
			t.Fatalf("Approve: %v", err)
		}
		api.execWG.Wait()
		if spawned.Load() == 0 {
			t.Fatal("approval after the run ended launched no session")
		}
		pollPRDTerminal(t, m, prd.ID, 5*time.Second)
		if got := statusNow(m, prd.ID); got != PRDCompleted {
			t.Errorf("status = %q, want completed after the restarted run", got)
		}
	})

	t.Run("held automaton is refused and starts nothing", func(t *testing.T) {
		m, api, prd, spawned := setup(t)
		if _, err := m.Hold(prd.ID, HoldRequest{Reason: "operator hold"}, "operator"); err != nil {
			t.Fatalf("Hold: %v", err)
		}
		if _, err := api.Approve(prd.ID, "operator", ""); err == nil {
			t.Fatal("Approve of a held Automaton succeeded, want a refusal")
		}
		api.execWG.Wait()
		if spawned.Load() != 0 {
			t.Errorf("held Automaton spawned %d sessions, want 0", spawned.Load())
		}
		if got := statusNow(m, prd.ID); got != PRDHeld {
			t.Errorf("status = %q, want held", got)
		}
	})

	t.Run("globally paused automaton is approved but not started", func(t *testing.T) {
		m, api, prd, spawned := setup(t)
		ps := pausedManager(t, m)
		pauseAll(t, ps)
		defer resumeAll(t, ps)
		if _, err := api.Approve(prd.ID, "operator", ""); err != nil {
			t.Fatalf("Approve: %v", err)
		}
		api.execWG.Wait()
		if spawned.Load() != 0 {
			t.Errorf("paused Automaton spawned %d sessions, want 0", spawned.Load())
		}
		if got := statusNow(m, prd.ID); got != PRDApproved {
			t.Errorf("status = %q, want approved and not running", got)
		}
	})

	t.Run("per-automaton paused automaton is approved but not started", func(t *testing.T) {
		m, api, prd, spawned := setup(t)
		ps := pausedManager(t, m)
		if _, err := ps.Pause(pause.ScopeProject, prd.ProjectDir, "freeze", "operator"); err != nil {
			t.Fatalf("Pause project: %v", err)
		}
		if _, err := api.Approve(prd.ID, "operator", ""); err != nil {
			t.Fatalf("Approve: %v", err)
		}
		api.execWG.Wait()
		if spawned.Load() != 0 {
			t.Errorf("project-paused Automaton spawned %d sessions, want 0", spawned.Load())
		}
		if got := statusNow(m, prd.ID); got != PRDApproved {
			t.Errorf("status = %q, want approved and not running", got)
		}
	})

	t.Run("approval while a run is live starts no second executor", func(t *testing.T) {
		m, api, prd, spawned := setup(t)
		if _, ok := api.claimRun(prd.ID); !ok {
			t.Fatal("claimRun: slot not free before the approval")
		}
		api.reviewWake.arm(prd.ID)
		if _, err := api.Approve(prd.ID, "operator", ""); err != nil {
			t.Fatalf("Approve while live: %v", err)
		}
		api.execWG.Wait()
		// The live executor is woken, so it walks again before it exits.
		if !api.reviewWake.takePending(prd.ID) {
			t.Error("the live executor was not woken; it would exit and leave the approval unstarted")
		}
		if spawned.Load() != 0 {
			t.Errorf("approval with a live run spawned %d sessions, want 0", spawned.Load())
		}
		api.releaseRun(prd.ID)
		if got := statusNow(m, prd.ID); got != PRDApproved {
			t.Errorf("status = %q, want approved", got)
		}
	})
}
