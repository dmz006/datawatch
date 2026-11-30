package autonomous

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"
)

// pauseWalkRig is an approved Automaton run through the API, with fake
// workers that record what was started.
type pauseWalkRig struct {
	m  *Manager
	a  *API
	id string

	mu      sync.Mutex
	spawned []string
}

// newPauseWalkRig builds the rig. during runs while the named task's worker
// is being verified.
func newPauseWalkRig(t *testing.T, limit int, tasks []Task, during func(r *pauseWalkRig, title string)) *pauseWalkRig {
	t.Helper()
	cfg := DefaultConfig()
	cfg.MaxConcurrentTasks = limit
	m, err := NewManager(t.TempDir(), cfg, fakeDecompose)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.CreatePRD("spec", t.TempDir(), "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Store().SetStories(p.ID, []Story{{Title: "S", Tasks: tasks}}); err != nil {
		t.Fatal(err)
	}
	cur, _ := m.Store().GetPRD(p.ID)
	cur.Status = PRDApproved
	if err := m.Store().SavePRD(cur); err != nil {
		t.Fatal(err)
	}
	r := &pauseWalkRig{m: m, a: NewAPI(m), id: p.ID}
	r.a.SetExecutors(func(_ context.Context, req SpawnRequest) (SpawnResult, error) {
		r.mu.Lock()
		r.spawned = append(r.spawned, req.Title)
		r.mu.Unlock()
		return SpawnResult{SessionID: "ses_" + req.Title}, nil
	}, func(_ context.Context, _ *PRD, k *Task) (VerificationResult, error) {
		if during != nil {
			during(r, k.Title)
		}
		return VerificationResult{OK: true, Summary: "ok"}, nil
	})
	t.Cleanup(func() { _ = r.a.WaitIdle(5 * time.Second) })
	return r
}

func (r *pauseWalkRig) started() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := slices.Clone(r.spawned)
	slices.Sort(out)
	return out
}

// runUntilExecutorExits waits for the executors to end by themselves
// (WaitIdle would cancel them).
func (r *pauseWalkRig) runUntilExecutorExits(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	go func() { r.a.execWG.Wait(); close(done) }()
	// The boot-resume scan and the executor are both counted.
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("the executor did not end by itself")
	}
}

func (r *pauseWalkRig) expect(t *testing.T, when string, status PRDStatus, started ...string) {
	t.Helper()
	got, _ := r.a.prdStatus(r.id)
	if got != status {
		t.Errorf("%s: Automaton status = %s, want %s", when, got, status)
	}
	if s := r.started(); !slices.Equal(s, started) {
		t.Errorf("%s: workers started = %v, want %v", when, s, started)
	}
}

func pauseDuring(t *testing.T, title string) func(*pauseWalkRig, string) {
	var once sync.Once
	return func(r *pauseWalkRig, k string) {
		if k != title {
			return
		}
		once.Do(func() {
			if _, err := r.a.Pause(r.id, "operator"); err != nil {
				t.Errorf("Pause: %v", err)
			}
		})
	}
}

func TestPauseStopsOneAtATimeRun(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tasks  []Task
		during string
		first  []string
		all    []string
	}{
		{"during the first of two", []Task{{Title: "one", Spec: "do one"}, {Title: "two", Spec: "do two"}}, "one", []string{"one"}, []string{"one", "two"}},
		{"during the last task", []Task{{Title: "one", Spec: "do one"}}, "one", []string{"one"}, []string{"one"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPauseWalkRig(t, 1, tc.tasks, pauseDuring(t, tc.during))
			if err := r.a.Run(r.id); err != nil {
				t.Fatalf("Run: %v", err)
			}
			r.runUntilExecutorExits(t)
			r.expect(t, "after pause", PRDPaused, tc.first...)
			if _, err := r.a.Resume(r.id, "operator"); err != nil {
				t.Fatalf("Resume: %v", err)
			}
			r.runUntilExecutorExits(t)
			r.expect(t, "after resume", PRDCompleted, tc.all...)
		})
	}
}

// A pause that lands while the story guardrail judges, after the last task,
// is not overwritten by the completion roll-up.
func TestPauseDuringStoryGuardrailIsNotOverwritten(t *testing.T) {
	r := newPauseWalkRig(t, 1, []Task{{Title: "one", Spec: "do one"}}, nil)
	cfg := r.m.Config()
	cfg.PerStoryGuardrails = []string{"rules"}
	cfg.VerificationModel = "ollama/qwen3.8:27b"
	r.m.SetConfig(cfg)
	var once sync.Once
	r.m.SetGuardrail(func(_ context.Context, inv GuardrailInvocation) (GuardrailVerdict, error) {
		once.Do(func() {
			if _, err := r.a.Pause(r.id, "operator"); err != nil {
				t.Errorf("Pause: %v", err)
			}
		})
		return GuardrailVerdict{Guardrail: inv.Guardrail, Outcome: "pass", VerdictAt: time.Now()}, nil
	})
	if err := r.a.Run(r.id); err != nil {
		t.Fatalf("Run: %v", err)
	}
	r.runUntilExecutorExits(t)
	r.expect(t, "after pause", PRDPaused, "one")
}

// Resume while the paused executor still drains a task in flight: the run
// carries on, and is never left running with no executor.
func TestResumeWhilePauseDrains(t *testing.T) {
	taskDone := func(r *pauseWalkRig, title string) bool {
		s, _ := r.m.Store().SnapshotPRD(r.id)
		for _, st := range s.Story {
			for _, k := range st.Tasks {
				if k.Title == title {
					return k.Status == TaskCompleted
				}
			}
		}
		return false
	}
	paused := make(chan struct{})
	r := newPauseWalkRig(t, 2, []Task{
		// Their own directories, so the two run side by side.
		{ID: "a", Title: "a", Spec: "do a", ProjectDir: t.TempDir()},
		{ID: "b", Title: "b", Spec: "do b", ProjectDir: t.TempDir()},
		{ID: "c", Title: "c", Spec: "do c", DependsOn: []string{"a", "b"}},
	}, func(r *pauseWalkRig, title string) {
		switch title {
		case "a":
			if _, err := r.a.Pause(r.id, "operator"); err != nil {
				t.Errorf("Pause: %v", err)
			}
			close(paused)
		case "b":
			<-paused
			for i := 0; i < 500 && !taskDone(r, "a"); i++ {
				time.Sleep(10 * time.Millisecond)
			}
			// The coordinator has a's result and is draining b.
			time.Sleep(300 * time.Millisecond)
			if _, err := r.a.Resume(r.id, "operator"); err != nil {
				t.Errorf("Resume: %v", err)
			}
		}
	})
	if err := r.a.Run(r.id); err != nil {
		t.Fatalf("Run: %v", err)
	}
	r.runUntilExecutorExits(t)
	r.expect(t, "after resume", PRDCompleted, "a", "b", "c")
}
