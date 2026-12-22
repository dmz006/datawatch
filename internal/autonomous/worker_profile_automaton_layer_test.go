package autonomous

import (
	"context"
	"testing"
)

// Source: docs/howto/worker-session-profiles.md "How a profile is resolved" (task, Automaton, global, kind, role).
func TestAutomatonWorkerProfileReachesEveryLaunch(t *testing.T) {
	settings := func(global string) func() WorkerProfileSettings {
		return func() WorkerProfileSettings {
			return WorkerProfileSettings{
				GlobalName:   global,
				RoleDefaults: map[string]string{"worker": "datawatch-tools", "verifier": "datawatch-tools", "judge": "datawatch-tools"},
			}
		}
	}
	rows := []struct {
		name, global, automaton, task string
		cleared                       bool
		want                          string
	}{
		{name: "the Automaton beats the global profile", global: "full", automaton: "minimal", want: "minimal"},
		{name: "a task that names its own profile wins", global: "full", automaton: "minimal", task: "digest", want: "digest"},
		{name: "a cleared name leaves the global profile", global: "full", automaton: "minimal", cleared: true, want: "full"},
		{name: "a cleared name with no global takes the role default", automaton: "minimal", cleared: true, want: "datawatch-tools"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
			if err != nil {
				t.Fatalf("NewManager: %v", err)
			}
			m.SetWorkerProfileSettings(settings(row.global))
			prd := plannedPRD(t, m, "one")
			if err := m.SetPRDWorkerProfile(prd.ID, row.automaton); err != nil {
				t.Fatalf("SetPRDWorkerProfile: %v", err)
			}
			if row.cleared {
				if err := m.SetPRDWorkerProfile(prd.ID, ""); err != nil {
					t.Fatalf("clear: %v", err)
				}
			}
			prd, _ = m.Store().GetPRD(prd.ID)
			task := &prd.Story[0].Tasks[0]
			m.Store().WithLock(func() {
				task.Kind, task.WorkerProfile = "implementation", row.task
				prd.Status = PRDApproved
			})
			if err := m.Store().SavePRD(prd); err != nil {
				t.Fatalf("SavePRD: %v", err)
			}

			var started []SpawnRequest
			spawn := func(_ context.Context, req SpawnRequest) (SpawnResult, error) {
				started = append(started, req)
				return SpawnResult{SessionID: "s-" + req.TaskID}, nil
			}
			if err := m.Run(context.Background(), prd.ID, spawn, nil); err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(started) == 0 {
				t.Fatal("no worker was started")
			}
			if got := started[0]; !got.WorkerProfileApplied || got.WorkerProfile.Name != row.want {
				t.Errorf("worker start = %q applied=%v, want %q", got.WorkerProfile.Name, got.WorkerProfileApplied, row.want)
			}

			prd, _ = m.Store().GetPRD(prd.ID)
			task = &prd.Story[0].Tasks[0]
			for _, role := range []string{"verifier", "judge"} {
				p, applied := m.ResolveSessionProfile(role, prd, task)
				if !applied || p.Name != row.want {
					t.Errorf("%s = %q applied=%v, want %q", role, p.Name, applied, row.want)
				}
			}

			if len(task.Attempts) == 0 {
				t.Fatal("the run left no attempt record")
			}
			if attempt := task.Attempts[0]; attempt.WorkerProfile != row.want {
				t.Errorf("attempt record worker_profile = %q, want %q", attempt.WorkerProfile, row.want)
			}
		})
	}
}
