package autonomous

import (
	"context"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// A task the pre-start verifier blocks stays blocked through the real walk,
// and the Automaton blocks as it does for any other blocked task.
func TestPrestartBlockStaysBlockedInWalk(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit int
	}{{"one at a time", 1}, {"pool", 2}} {
		t.Run(tc.name, func(t *testing.T) {
			SetChecksConfig(config.AutonomousChecksConfig{PreStartVerifier: config.ChecksModeOn})
			t.Cleanup(func() { SetChecksConfig(config.AutonomousChecksConfig{}) })
			cfg := DefaultConfig()
			cfg.MaxConcurrentTasks = tc.limit
			m, err := NewManager(t.TempDir(), cfg, fakeDecompose)
			if err != nil {
				t.Fatal(err)
			}
			p, err := m.CreatePRD("spec", t.TempDir(), "", "", "")
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Store().SetStories(p.ID, []Story{{Title: "S", Tasks: []Task{
				{ID: "a1", Title: "one", Spec: "do one", VerificationScript: ".datawatch/verify/missing.sh"},
				{ID: "a2", Title: "two", Spec: "do two", DependsOn: []string{"a1"}},
			}}}); err != nil {
				t.Fatal(err)
			}
			cur, _ := m.Store().GetPRD(p.ID)
			cur.Status = PRDApproved
			if err := m.Store().SavePRD(cur); err != nil {
				t.Fatal(err)
			}
			spawns := 0
			if err := m.Run(context.Background(), p.ID, func(_ context.Context, _ SpawnRequest) (SpawnResult, error) {
				spawns++
				return SpawnResult{SessionID: "s"}, nil
			}, fakeVerify); err != nil {
				t.Fatalf("Run: %v", err)
			}
			got, _ := m.Store().SnapshotPRD(p.ID)
			one, two := got.Story[0].Tasks[0], got.Story[0].Tasks[1]
			if one.Status != TaskBlocked || !strings.HasPrefix(one.Error, "verifier_prestart: ") {
				t.Errorf("task one = %s %q, want blocked by the pre-start verifier", one.Status, one.Error)
			}
			if two.Status == TaskFailed || two.Status == TaskCompleted {
				t.Errorf("task two = %s, want it left waiting", two.Status)
			}
			if got.Status != PRDBlocked {
				t.Errorf("Automaton = %s, want blocked", got.Status)
			}
			if spawns != 0 {
				t.Errorf("workers started = %d, want 0", spawns)
			}
		})
	}
}
