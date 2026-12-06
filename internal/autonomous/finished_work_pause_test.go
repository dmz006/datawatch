package autonomous

import (
	"context"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/pause"
)

// 02-F026: the finished-work pass obeys the operator pause (docs/howto/pause-new-work.md).
func TestFinishedWorkSweepDoesNothingWhilePaused(t *testing.T) {
	cases := []struct {
		name  string
		scope pause.Scope
		dir   string
		run   func(m *Manager, at time.Time)
	}{
		{"global pause, idle tick", pause.ScopeGlobal, "", func(m *Manager, at time.Time) { m.FinishedWorkTick(context.Background(), at) }},
		{"project pause, sweep", pause.ScopeProject, "/proj", func(m *Manager, at time.Time) { m.RunFinishedWorkSweep(context.Background(), at) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			git := &composeGit{aumGit: &aumGit{ahead: map[string]string{"work/a": "3\n"}}, tips: map[string]string{"work/a": "tip1"}}
			r := newComposeRig(t, git, 1)
			r.h.m.now = func() time.Time { return r.at }
			id := r.finish(t, 0, PRDCompleted, "work/a", r.at.Add(-48*time.Hour))
			p := r.get(t, id)
			p.ProjectDir = "/proj"
			if err := r.h.m.Store().SavePRD(p); err != nil {
				t.Fatal(err)
			}
			r.touch(t, id, r.at.Add(-48*time.Hour))

			ps := newPauseStore(t)
			r.h.m.SetPauseGate(ps)
			if _, err := ps.Pause(tc.scope, tc.dir, "release freeze", "operator"); err != nil {
				t.Fatal(err)
			}
			before := len(r.get(t, id).Decisions)

			tc.run(r.h.m, r.at)

			if n := len(r.openQuestions(id)); n != 0 {
				t.Errorf("paused: %d finished-work question(s) raised, want 0", n)
			}
			if n := len(r.get(t, id).Decisions); n != before {
				t.Errorf("paused: decision log grew from %d to %d line(s)", before, n)
			}
			if n := len(r.h.m.FinishedWorkSweep().SweepFindings()); n != 0 {
				t.Errorf("paused: %d finding(s) recorded, want 0", n)
			}

			if _, err := ps.Resume(tc.scope, tc.dir, "operator", "done"); err != nil {
				t.Fatal(err)
			}
			tc.run(r.h.m, r.at)
			if n := len(r.openQuestions(id)); n != 1 {
				t.Errorf("after resume: %d finished-work question(s), want 1", n)
			}
		})
	}
}
