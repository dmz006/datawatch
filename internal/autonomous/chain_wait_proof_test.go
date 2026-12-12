package autonomous

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
)

func landingWaits(a *Automation, name string) int {
	n := 0
	for _, d := range a.Decisions {
		if d.Kind == "waiting" && strings.Contains(d.Note, name) && strings.Contains(d.Note, "to land") {
			n++
		}
	}
	return n
}

func runsOf(h *coordHarness, i int) int {
	runs, _ := h.fake.counts()
	return countOf(runs, h.prds[i].ID)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out: %s", what)
}

// docs/datawatch-definitions.md, Automation: "the next member starts when the previous one has landed".
func TestChainWaitsForProofThenAdvancesOnce(t *testing.T) {
	t.Run("a running member is built, then lands", func(t *testing.T) {
		h := newCoordHarness(t, 2)
		a := h.force(h.makeAuto([][3]string{{"m1", "", ""}}, 2))
		h.c.Start()
		t.Cleanup(h.c.Stop)
		move := func(from, to PRDStatus) {
			h.setStatus(0, to)
			p, _ := h.m.store.GetPRD(h.prds[0].ID)
			h.m.emitPRDStatus(p, from, nil, nil)
		}

		move(PRDRunning, PRDBuiltAwaitingProof)
		eventually(t, "the Automation says it waits for the landing", func() bool { return landingWaits(h.get(a), "alpha") == 1 })
		h.c.reconcile()
		h.c.reconcile()
		got := h.get(a)
		if got.Status != AutomationActive || got.CurrentMemberID != "m0" || got.IdleSince != nil || h.member(a, "m0").Status != MemberRunning {
			t.Fatalf("built member: status=%s cursor=%q idle=%v member=%s, want an active chain still on m0",
				got.Status, got.CurrentMemberID, got.IdleSince, h.member(a, "m0").Status)
		}
		if n := landingWaits(got, "alpha"); n != 1 {
			t.Fatalf("wait recorded %d times, want 1", n)
		}
		if n := runsOf(h, 1); n != 0 {
			t.Fatalf("next member started %d times before the landing", n)
		}

		move(PRDBuiltAwaitingProof, PRDCompleted)
		eventually(t, "the next member starts on landing", func() bool { return runsOf(h, 1) == 1 })
		h.event(0, PRDCompleted)
		h.c.reconcile()
		if n := runsOf(h, 1); n != 1 {
			t.Fatalf("next member started %d times, want exactly 1", n)
		}
	})

	t.Run("the chain reaches a member that is already built", func(t *testing.T) {
		for _, restart := range []bool{false, true} {
			h := newCoordHarness(t, 3)
			a := h.force(h.makeAuto([][3]string{{"m1", "", ""}, {"m2", "", ""}}, 3))
			h.setStatus(1, PRDBuiltAwaitingProof)
			h.setStatus(0, PRDCompleted)
			h.event(0, PRDCompleted)
			h.c.reconcile()
			h.c.reconcile()
			got := h.get(a)
			if got.Status != AutomationActive || got.CurrentMemberID != "m1" || landingWaits(got, "bravo") != 1 {
				t.Fatalf("restart=%v: status=%s cursor=%q waits=%d, want active and waiting once on m1",
					restart, got.Status, got.CurrentMemberID, landingWaits(got, "bravo"))
			}
			if runsOf(h, 1) != 0 || runsOf(h, 2) != 0 {
				t.Fatalf("restart=%v: a member started while m1 had not landed", restart)
			}
			h.setStatus(1, PRDCompleted)
			if !restart {
				h.event(1, PRDCompleted)
			}
			h.c.reconcile()
			h.c.reconcile()
			if n := runsOf(h, 2); n != 1 {
				t.Fatalf("restart=%v: m2 started %d times, want exactly 1 (%+v)", restart, n, h.get(a).Decisions)
			}
		}
	})

	t.Run("a fork branch that is already built keeps the join waiting", func(t *testing.T) {
		h := newCoordHarness(t, 4)
		st := newBranchStarter()
		a := h.activateEntry(h.build(h.forkMembers("all_must_succeed", "p1"), st))
		joinRuns := func() int {
			st.mu.Lock()
			defer st.mu.Unlock()
			return countOf(st.runs, h.prdID(3))
		}
		h.setStatus(1, PRDBuiltAwaitingProof)
		h.startFork(a)
		got := h.get(a)
		if got.Status != AutomationActive || h.member(a, "b1").Status == MemberFailed || landingWaits(got, "bravo") != 1 {
			t.Fatalf("status=%s b1=%s waits=%d, want the branch waiting", got.Status, h.member(a, "b1").Status, landingWaits(got, "bravo"))
		}
		h.setStatus(2, PRDCompleted)
		h.event(2, PRDCompleted)
		if n := joinRuns(); n != 0 {
			t.Fatalf("the join fired %d times with a branch not landed", n)
		}
		h.setStatus(1, PRDCompleted)
		h.event(1, PRDCompleted)
		if n := joinRuns(); n != 1 {
			t.Fatalf("member after the join started %d times, want 1", n)
		}
	})

	t.Run("a built member's branch stays in the merge-pending check", func(t *testing.T) {
		th, git := newMergePendingHarness(t, config.MergePendingModeOn, 10)
		th.h.setStatus(0, PRDBuiltAwaitingProof)
		th.h.c.triagePass()
		th.advance(10 * time.Minute)
		th.h.c.triagePass()
		if git.count("rev-list") == 0 || th.h.alertCount("warn|Automaton alpha merge pending") != 1 {
			t.Fatalf("rev-list=%d alerts=%v, want one merge-pending alert", git.count("rev-list"), th.h.alerts)
		}
	})
}

// docs/datawatch-definitions.md, Automation: built work uses no lane and what is sequenced after it waits.
func TestLaneFillNewStatus(t *testing.T) {
	h := newLaneFillHarness(t, "shadow")
	base := h.addPRD("base work", PRDBuiltAwaitingProof, "gpu", "pi-prompt")
	next := h.addPRD("later work", PRDApproved, "gpu", "pi-prompt")
	next.Spec = "sequenced after " + base.ID
	if err := h.m.store.SavePRD(next); err != nil {
		t.Fatal(err)
	}
	candidates := func() map[string]LaneFillCandidate {
		in, _ := h.c.laneFillSnapshot(context.Background(), h.m.Config().LaneFill, h.now)
		out := map[string]LaneFillCandidate{}
		for _, c := range in.Candidates {
			out[c.ID] = c
		}
		return out
	}

	got := candidates()
	if _, ok := got[base.ID]; ok {
		t.Errorf("built Automaton is a lane candidate")
	}
	if laneUtilizationAutomatonUsesLane(PRDBuiltAwaitingProof) {
		t.Errorf("built Automaton is counted as using a lane")
	}
	why := got[next.ID].HoldReason
	for _, want := range []string{base.ID, "built, awaiting proof", "to land"} {
		if !strings.Contains(why, want) {
			t.Errorf("hold reason %q does not say %q", why, want)
		}
	}
	if got[next.ID].HoldCode != LaneFillReasonSequencedAfterUnshipped {
		t.Errorf("hold code = %q", got[next.ID].HoldCode)
	}

	base.Status = PRDCompleted
	if err := h.m.store.SavePRD(base); err != nil {
		t.Fatal(err)
	}
	if why := candidates()[next.ID].HoldReason; why != "" {
		t.Errorf("after the landing the wait still holds: %q", why)
	}
}

// docs/datawatch-definitions.md, Automation: built work has not landed, so what waits on it keeps waiting.
func TestParentTaskWaitsForChildToLand(t *testing.T) {
	setup := func(t *testing.T) (*Manager, *API, *PRD) {
		cfg := DefaultConfig()
		cfg.MaxRecursionDepth = 3
		cfg.AutoApproveChildren = true
		m, err := NewManager(t.TempDir(), cfg, fakeDecompose)
		if err != nil {
			t.Fatal(err)
		}
		p, err := m.CreatePRD("spec", t.TempDir(), "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Store().SetStories(p.ID, []Story{{Title: "S", Tasks: []Task{{Title: "spawn", Spec: "build child", SpawnPRD: true}}}}); err != nil {
			t.Fatal(err)
		}
		p, _ = m.Store().GetPRD(p.ID)
		p.Status = PRDApproved
		if err := m.Store().SavePRD(p); err != nil {
			t.Fatal(err)
		}
		return m, NewAPI(m), p
	}
	waitParent := func(t *testing.T, m *Manager, a *API, id string, st PRDStatus, task TaskStatus) Task {
		t.Helper()
		var got *PRD
		for i := 0; i < 500; i++ {
			got, _ = m.Store().SnapshotPRD(id)
			if got.Status == st && got.Story[0].Tasks[0].Status == task && !a.executorLive(id) {
				return got.Story[0].Tasks[0]
			}
			time.Sleep(10 * time.Millisecond)
		}
		k := got.Story[0].Tasks[0]
		t.Fatalf("parent = %s, task = %s %q; want %s / %s", got.Status, k.Status, k.Error, st, task)
		return Task{}
	}
	land := func(t *testing.T, m *Manager, childID string) {
		child, _ := m.Store().GetPRD(childID)
		child.Status = PRDCompleted
		if err := m.Store().SavePRD(child); err != nil {
			t.Fatal(err)
		}
		m.emitPRDStatus(child, PRDBuiltAwaitingProof, nil, nil)
	}
	check := func(t *testing.T, m *Manager, a *API, parentID string) {
		t.Helper()
		k := waitParent(t, m, a, parentID, PRDBlocked, TaskBlocked)
		if !strings.Contains(k.Error, k.ChildPRDID) || !strings.Contains(k.Error, "to land") {
			t.Fatalf("task says %q, want it to name child %s and the landing", k.Error, k.ChildPRDID)
		}
		if n := len(m.Store().ListChildPRDs(parentID)); n != 1 {
			t.Fatalf("children = %d, want 1", n)
		}
		land(t, m, k.ChildPRDID)
		waitParent(t, m, a, parentID, PRDCompleted, TaskCompleted)
		if n := len(m.Store().ListChildPRDs(parentID)); n != 1 {
			t.Fatalf("children after the landing = %d, want 1", n)
		}
	}

	t.Run("the child's own run ends built", func(t *testing.T) {
		m, a, p := setup(t)
		// The completion review runs only for a project that has a rules file.
		if err := os.WriteFile(filepath.Join(p.ProjectDir, "AGENT.md"), []byte("# Rules\n\nKeep it small.\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg := m.Config()
		cfg.PerPRDGuardrails = []string{"rules-review"}
		cfg.GuardrailModel = "stand-in-judge"
		m.SetConfig(cfg)
		// Stands in for the roll-up that writes built, which does not exist yet: the
		// child turns built during its completion check, so no completed is written.
		m.SetGuardrail(func(_ context.Context, req GuardrailInvocation) (GuardrailVerdict, error) {
			if prd, ok := m.Store().GetPRD(req.PRDID); ok && prd.ParentPRDID != "" {
				m.Store().WithLock(func() { prd.Status = PRDBuiltAwaitingProof })
			}
			return GuardrailVerdict{Outcome: "pass"}, nil
		})
		a.SetExecutors(fakeSpawn, fakeVerify)
		t.Cleanup(func() { _ = a.WaitIdle(5 * time.Second) })
		if err := a.Run(p.ID); err != nil {
			t.Fatal(err)
		}
		check(t, m, a, p.ID)
	})

	t.Run("a rerun finds the child built", func(t *testing.T) {
		m, a, p := setup(t)
		taskID := p.Story[0].Tasks[0].ID
		child, err := m.Store().CreatePRDWithParent("build child", p.ProjectDir, "", "", "", p.ID, taskID, 1)
		if err != nil {
			t.Fatal(err)
		}
		m.Store().WithLock(func() { child.Status = PRDBuiltAwaitingProof })
		if err := m.Store().SavePRD(child); err != nil {
			t.Fatal(err)
		}
		m.Store().MutateTask(taskID, func(tk *Task) { tk.ChildPRDID = child.ID })
		a.SetExecutors(fakeSpawn, fakeVerify)
		t.Cleanup(func() { _ = a.WaitIdle(5 * time.Second) })
		if err := a.Run(p.ID); err != nil {
			t.Fatal(err)
		}
		check(t, m, a, p.ID)
	})
}

// docs/datawatch-definitions.md, Automation: built work holds no budget gate; the chain waits for its landing.
func TestBuiltMemberIsNotStoppedByBudget(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    *BudgetPolicy
	}{
		{"lifetime ceiling", claudeLifetime(10)},
		{"day ceiling", claudeDay(10)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGateHarness(t, 2, nil)
			g.setStatus(1, PRDBuiltAwaitingProof)
			a := g.activateRunning(g.create(tc.p, 2))
			g.overCeiling(25)
			g.finishFirst()
			eventually(t, "m0 ends", func() bool { return g.member(a, "m0").Status == MemberCompleted })
			got := g.get(a)
			if got.Status != AutomationActive || got.CurrentMemberID != "m1" || landingWaits(got, "bravo") != 1 {
				t.Fatalf("status=%s cursor=%q waits=%d, want active and waiting once on m1",
					got.Status, got.CurrentMemberID, landingWaits(got, "bravo"))
			}
			g.setStatus(1, PRDCompleted)
			g.event(1, PRDCompleted)
			g.c.reconcile()
			if got = g.get(a); got.Status != AutomationCompleted {
				t.Fatalf("after landing: status=%s, want completed", got.Status)
			}
		})
	}
}

// docs/datawatch-definitions.md, Automation: a built member keeps its work tree and branch until it lands.
func TestBuiltMemberKeepsItsWorktreeWhenItsBranchIsMerged(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status PRDStatus
		keeps  bool
	}{
		{"completed member is released", PRDCompleted, false},
		{"built member is kept", PRDBuiltAwaitingProof, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			th, git := newMergePendingHarness(t, config.MergePendingModeOn, 10)
			git.setMerged("branch-1", "base-2")
			wtDir := t.TempDir()
			th.h.m.mu.Lock()
			th.h.m.cfg.WorktreeDir = wtDir
			th.h.m.mu.Unlock()
			prdID := th.h.prds[0].ID
			scripts := filepath.Join(wtDir, prdID, ".datawatch", "verify")
			if err := os.MkdirAll(scripts, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(scripts, "x.sh"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			th.h.setStatus(0, tc.status)
			th.h.c.triagePass()
			_, err := os.Stat(savedVerifyScriptsDir(wtDir, prdID))
			released := err == nil
			if released != !tc.keeps {
				t.Fatalf("status=%s: release ran=%v, want %v", tc.status, released, !tc.keeps)
			}
		})
	}
}

// docs/datawatch-definitions.md, Automation: a built member is waited for after a restart, with no event.
func TestBuiltMemberAfterRestartGetsOneWaitNote(t *testing.T) {
	h := newCoordHarness(t, 2)
	a := h.force(h.makeAuto([][3]string{{"m1", "", ""}}, 2))
	h.c.Start()
	t.Cleanup(h.c.Stop)
	eventually(t, "m0 is running", func() bool { return h.member(a, "m0").Status == MemberRunning })
	h.setStatus(0, PRDBuiltAwaitingProof)
	h.c.reconcile()
	h.c.reconcile()
	got := h.get(a)
	if got.Status != AutomationActive || got.CurrentMemberID != "m0" || landingWaits(got, "alpha") != 1 {
		t.Fatalf("status=%s cursor=%q waits=%d, want active and waiting once on m0",
			got.Status, got.CurrentMemberID, landingWaits(got, "alpha"))
	}
}

// docs/datawatch-definitions.md, Automation: a member the chain reached but did not start waits for its landing.
func TestNotStartedMemberReadingBuiltGetsOneWaitNote(t *testing.T) {
	h := newCoordHarness(t, 2)
	a := h.makeAuto([][3]string{{"m1", "", ""}}, 2)
	h.forceState(a, func(a *Automation) {
		a.Status = AutomationActive
		a.CurrentMemberID = a.EntryMemberID
	})
	h.setStatus(0, PRDBuiltAwaitingProof)
	h.c.reconcile()
	h.c.reconcile()
	got := h.get(a)
	if got.Status != AutomationActive || got.CurrentMemberID != "m0" || landingWaits(got, "alpha") != 1 {
		t.Fatalf("status=%s cursor=%q waits=%d, want active and waiting once on m0",
			got.Status, got.CurrentMemberID, landingWaits(got, "alpha"))
	}
	if n := runsOf(h, 0); n != 0 {
		t.Fatalf("member started %d times while built", n)
	}
}
