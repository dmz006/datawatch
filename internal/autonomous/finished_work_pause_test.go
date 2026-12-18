package autonomous

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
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

// 02-F026: a project pause stops the weekly audit from recording findings for that project.
func TestFinishedWorkTickRecordsNothingForAPausedProject(t *testing.T) {
	r, id := probeRig(t)
	ps := newPauseStore(t)
	r.h.m.SetPauseGate(ps)
	if _, err := ps.Pause(pause.ScopeProject, "/proj", "release freeze", "operator"); err != nil {
		t.Fatal(err)
	}
	r.h.m.FinishedWorkTick(context.Background(), r.at)
	if n := len(r.h.m.FinishedWorkSweep().SweepFindings()); n != 0 {
		t.Errorf("paused project: %d finding(s) recorded, want 0", n)
	}
	if n := len(r.openQuestions(id)); n != 0 {
		t.Errorf("paused project: %d finished-work question(s) raised, want 0", n)
	}
}

// docs/howto/finished-work.md §4: under a project pause, findings already stored stay as they are.
// Stand-in: composeGit fakes the git repository; a run against a real repository stays unverified.
func TestFinishedWorkAuditKeepsStoredFindingsOfAPausedProject(t *testing.T) {
	r, id := probeRig(t)
	r.h.m.FinishedWorkSweep().Replace([]FinishedWorkFinding{
		{Automaton: id, Title: "kept", Branch: "work/a", Cause: "probe_cause"},
		{Automaton: "no-such-automaton", Title: "other", Cause: "other_cause"},
	})
	ps := newPauseStore(t)
	r.h.m.SetPauseGate(ps)
	if _, err := ps.Pause(pause.ScopeProject, "/proj", "release freeze", "operator"); err != nil {
		t.Fatal(err)
	}
	res, err := r.h.m.RunFinishedWorkAudit(context.Background(), r.at)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := r.h.m.FinishedWorkSweep().Get(id)
	if !ok || got.Cause != "probe_cause" || got.Title != "kept" {
		t.Errorf("stored finding after the audit: ok=%v %+v, want it unchanged", ok, got)
	}
	if res.ByCause["probe_cause"] != 1 || res.ByCause["other_cause"] != 0 {
		t.Errorf("by_cause = %v, want probe_cause 1 and no other_cause", res.ByCause)
	}
}

func probeRig(t *testing.T) (*fwRig, string) {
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
	return r, id
}

// 02-F026 digest: a global pause holds the daily digest (docs/howto/pause-new-work.md).
// Stand-in: composeGit fakes the git repository; a run against a real repository stays unverified.
func TestProbeDigestHeldWhilePaused(t *testing.T) {
	r, _ := probeRig(t)
	sent := 0
	r.h.m.SetAlertSink(func(n alerts.Notice) string {
		title, _ := n.Text()
		if strings.HasPrefix(title, "Finished work waiting") {
			sent++
		}
		return "a1"
	})
	r.h.m.FinishedWorkSweep().Replace([]FinishedWorkFinding{{Automaton: "x", Title: "x", Branch: "work/x"}})
	ps := newPauseStore(t)
	r.h.m.SetPauseGate(ps)
	if _, err := ps.Pause(pause.ScopeGlobal, "", "release freeze", "operator"); err != nil {
		t.Fatal(err)
	}
	r.h.m.RunFinishedWorkSweep(context.Background(), r.at)
	if sent != 0 {
		t.Errorf("paused: %d digest(s) sent, want 0", sent)
	}
}
