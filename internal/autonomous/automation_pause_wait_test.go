package autonomous

// Behaviour under test: docs/howto/pause-new-work.md, "What a pause holds".

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/pause"
)

// pausingStarter refuses a run through the real API while the pause holds it, and is the fake starter otherwise.
type pausingStarter struct {
	*fakeStarter
	ps *pause.Store
}

func (s pausingStarter) Run(id string) error {
	if prd, ok := s.m.store.GetPRD(id); ok {
		if _, paused := s.ps.Blocked(prd.ProjectDir); paused {
			return NewAPI(s.m).Run(id)
		}
	}
	return s.fakeStarter.Run(id)
}

func pauseWaitRig(t *testing.T, n int) (*coordHarness, *pause.Store) {
	t.Helper()
	h := newCoordHarness(t, n)
	ps := newPauseStore(t)
	h.m.SetPauseGate(ps)
	h.c.starter = pausingStarter{fakeStarter: h.fake, ps: ps}
	return h, ps
}

func operatorPause(t *testing.T, ps *pause.Store) {
	t.Helper()
	if _, err := ps.Pause(pause.ScopeGlobal, "", "release freeze", "operator"); err != nil {
		t.Fatal(err)
	}
}

func operatorResume(t *testing.T, ps *pause.Store) {
	t.Helper()
	if _, err := ps.Resume(pause.ScopeGlobal, "", "operator", ""); err != nil {
		t.Fatal(err)
	}
}

func pauseNotes(a *Automation) int {
	n := 0
	for _, d := range a.Decisions {
		if d.Kind == "advance" && strings.Contains(d.Note, "waits for the operator pause to end") {
			n++
		}
	}
	return n
}

// requireWaiting checks that member memID waits as a held member does: active, pending, cursor kept, not idle.
func requireWaiting(t *testing.T, h *coordHarness, a *Automation, memID string) {
	t.Helper()
	got := h.get(a)
	m := h.member(got, memID)
	if got.Status != AutomationActive || got.IdleSince != nil {
		t.Fatalf("status=%s idle=%v, want active and not idle", got.Status, got.IdleSince)
	}
	if m.Status != MemberPending || m.StartedAt != nil || !isLiveCursor(got, memID) {
		t.Fatalf("member=%+v cursors=%v, want pending, not started, holding its cursor", m, got.ActiveCursors)
	}
}

func requireStartedOnce(t *testing.T, h *coordHarness, a *Automation, memID string, prd int) {
	t.Helper()
	runs, _ := h.fake.counts()
	if countOf(runs, h.prdID(prd)) != 1 {
		t.Fatalf("starter runs = %v, want %s exactly once", runs, h.prdID(prd))
	}
	if m := h.member(a, memID); m.Status != MemberRunning || m.StartedAt == nil {
		t.Fatalf("member=%+v, want running", m)
	}
}

func requireNothingRan(t *testing.T, h *coordHarness) {
	t.Helper()
	if runs, _ := h.fake.counts(); len(runs) != 0 {
		t.Fatalf("starter runs = %v, want none while paused", runs)
	}
}

func twoMemberChain(h *coordHarness) *Automation {
	return h.buildEntry("m0", []AutomationMember{{ID: "m0", PRDID: h.prdID(0), OnComplete: "m1"}, {ID: "m1", PRDID: h.prdID(1)}}, nil)
}

func activatePaused(t *testing.T, h *coordHarness, a *Automation) *Automation {
	t.Helper()
	got, err := h.c.activate(a.ID, "alice", 0)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// docs/howto/pause-new-work.md: the refusal the operator sees is the same text as before.
func TestPauseMemberWaitRefusalTextIsUnchanged(t *testing.T) {
	h, ps := pauseWaitRig(t, 1)
	operatorPause(t, ps)
	b, _ := ps.Blocked("")
	err := NewAPI(h.m).Run(h.prdID(0))
	want := fmt.Sprintf("automaton %q: %s", h.prdID(0), b.Message())
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// docs/howto/pause-new-work.md: approving a draft first member under a pause leaves it waiting, and it starts after resume.
func TestPauseMemberWaitApprovedDraftFirstMemberStartsAfterResume(t *testing.T) {
	h, ps := pauseWaitRig(t, 2)
	h.setStatus(0, PRDDraft)
	a := activatePaused(t, h, twoMemberChain(h))
	operatorPause(t, ps)
	blocked := h.alertCount("warn|Automation blocked")

	h.setStatus(0, PRDNeedsReview)
	if _, err := NewAPI(h.m).Approve(h.prdID(0), "alice", ""); err != nil {
		t.Fatalf("approve: %v", err)
	}
	h.c.onMemberApproved(a.ID, h.prdID(0))

	requireWaiting(t, h, a, "m0")
	requireNothingRan(t, h)
	if got := h.get(a); got.CurrentMemberID != "m0" || pauseNotes(got) != 1 {
		t.Fatalf("cursor=%q notes=%d, want m0 and one waiting note", got.CurrentMemberID, pauseNotes(got))
	}
	if n := h.alertCount("warn|Automation blocked"); n != blocked {
		t.Fatalf("blocked alerts went %d -> %d, want no new one", blocked, n)
	}

	operatorResume(t, ps)
	h.c.checkPauseWaits()
	requireStartedOnce(t, h, a, "m0", 0)
	h.c.checkPauseWaits()
	requireStartedOnce(t, h, a, "m0", 0)
}

// docs/howto/pause-new-work.md: activating under a pause does not block.
func TestPauseMemberWaitActivationWaits(t *testing.T) {
	h, ps := pauseWaitRig(t, 2)
	operatorPause(t, ps)
	a := activatePaused(t, h, twoMemberChain(h))
	if a.Status != AutomationActive {
		t.Fatalf("activate returned status %s, want active", a.Status)
	}
	requireWaiting(t, h, a, "m0")
	requireNothingRan(t, h)
	if n := h.alertCount("warn|"); n != 0 {
		t.Fatalf("%d warn alerts, want none: %v", n, h.alerts)
	}
	operatorResume(t, ps)
	h.c.checkPauseWaits()
	requireStartedOnce(t, h, a, "m0", 0)
}

// docs/howto/pause-new-work.md: the step to a next member waits too.
func TestPauseMemberWaitNextMemberWaits(t *testing.T) {
	h, ps := pauseWaitRig(t, 2)
	a := activatePaused(t, h, twoMemberChain(h))
	operatorPause(t, ps)
	h.setStatus(0, PRDCompleted)
	h.event(0, PRDCompleted)
	requireWaiting(t, h, a, "m1")
	if n := h.alertCount("warn|"); n != 0 {
		t.Fatalf("%d warn alerts, want none: %v", n, h.alerts)
	}
	operatorResume(t, ps)
	h.c.checkPauseWaits()
	requireStartedOnce(t, h, a, "m1", 1)
}

// docs/howto/pause-new-work.md: a fork branch refused by the pause waits and is not recorded as failed.
func TestPauseMemberWaitForkBranchesWait(t *testing.T) {
	h, ps := pauseWaitRig(t, 4)
	a := activatePaused(t, h, h.buildEntry("e0", h.forkMembers(BranchAllMustSucceed, ""), nil))
	operatorPause(t, ps)
	h.startFork(a)
	requireWaiting(t, h, a, "b1")
	requireWaiting(t, h, a, "b2")
	if j := h.member(a, "j1"); j.Status != MemberRunning {
		t.Fatalf("join=%+v, want still waiting", j)
	}
	operatorResume(t, ps)
	h.c.checkPauseWaits()
	h.c.checkPauseWaits()
	requireStartedOnce(t, h, a, "b1", 1)
	requireStartedOnce(t, h, a, "b2", 2)
}

// docs/howto/pause-new-work.md: a coordinator started while paused (a restart) leaves the member waiting.
func TestPauseMemberWaitRestartWhilePaused(t *testing.T) {
	h, ps := pauseWaitRig(t, 2)
	operatorPause(t, ps)
	a := activatePaused(t, h, twoMemberChain(h))

	restarted := NewCoordinator(h.m, h.c.starter)
	restarted.alertFn, restarted.auditFn = h.c.alertFn, h.c.auditFn
	restarted.reconcile()
	requireWaiting(t, h, a, "m0")
	requireNothingRan(t, h)

	operatorResume(t, ps)
	restarted.checkPauseWaits()
	requireStartedOnce(t, h, a, "m0", 0)
}

// docs/howto/pause-new-work.md: a fork branch whose start the restart interrupted waits as well.
func TestPauseMemberWaitRestartInterruptedBranch(t *testing.T) {
	h, ps := pauseWaitRig(t, 4)
	a := h.buildEntry("e0", h.forkMembers(BranchAllMustSucceed, ""), nil)
	h.setStatus(0, PRDCompleted)
	h.forceState(a, func(a *Automation) {
		now := time.Now()
		a.Status, a.StartedAt = AutomationActive, &now
		automationMember(a, "e0").Status = MemberCompleted
		automationMember(a, "f1").Status = MemberCompleted
		for _, id := range []string{"j1", "b1", "b2"} {
			m := automationMember(a, id)
			m.Status, m.StartedAt = MemberRunning, &now
		}
		addCursor(a, "b1")
		addCursor(a, "b2")
	})
	operatorPause(t, ps)
	h.c.reconcile()
	requireWaiting(t, h, a, "b1")
	requireWaiting(t, h, a, "b2")
	operatorResume(t, ps)
	h.c.checkPauseWaits()
	requireStartedOnce(t, h, a, "b1", 1)
	requireStartedOnce(t, h, a, "b2", 2)
}

// docs/howto/pause-new-work.md: a held member is not rewritten while the pause lasts.
func TestPauseMemberWaitWritesNothingWhilePaused(t *testing.T) {
	h, ps := pauseWaitRig(t, 2)
	operatorPause(t, ps)
	a := activatePaused(t, h, twoMemberChain(h))
	before := h.get(a)

	h.c.checkPauseWaits()
	h.c.checkPauseWaits()
	h.c.startPendingCursors(h.get(a))
	h.c.reconcile()

	after := h.get(a)
	if after.Version != before.Version || len(after.Decisions) != len(before.Decisions) || pauseNotes(after) != 1 {
		t.Fatalf("version %d -> %d, decisions %d -> %d, notes=%d, want no write", before.Version, after.Version, len(before.Decisions), len(after.Decisions), pauseNotes(after))
	}
	requireNothingRan(t, h)
}

// docs/howto/pause-new-work.md: only the pause makes a member wait; a member that is not approved still blocks.
func TestPauseMemberWaitUnapprovedMemberStillBlocks(t *testing.T) {
	h, ps := pauseWaitRig(t, 2)
	a := activatePaused(t, h, twoMemberChain(h))
	operatorPause(t, ps)
	h.setStatus(1, PRDDraft)
	h.setStatus(0, PRDCompleted)
	h.event(0, PRDCompleted)
	if got := h.get(a); got.Status != AutomationBlocked || got.IdleSince == nil || h.alertCount("warn|Automation blocked") != 1 {
		t.Fatalf("status=%s alerts=%v, want blocked with one alert", got.Status, h.alerts)
	}
}

// docs/howto/pause-new-work.md: any other refused start still blocks.
func TestPauseMemberWaitOtherStartFailureStillBlocks(t *testing.T) {
	h, _ := pauseWaitRig(t, 1)
	h.fake.runErr = errors.New("paused by operator (looks alike, is not the pause refusal)")
	a := activatePaused(t, h, h.buildEntry("m0", []AutomationMember{{ID: "m0", PRDID: h.prdID(0)}}, nil))
	if got := h.get(a); got.Status != AutomationBlocked || h.alertCount("warn|Automation blocked") != 1 || pauseNotes(got) != 0 {
		t.Fatalf("status=%s alerts=%v, want blocked with one alert", got.Status, h.alerts)
	}
}

// docs/howto/pause-new-work.md: the coordinator's own tick starts the member after resume.
func TestPauseMemberWaitIdleTickStartsAfterResume(t *testing.T) {
	h, ps := pauseWaitRig(t, 2)
	operatorPause(t, ps)
	a := activatePaused(t, h, twoMemberChain(h))
	operatorResume(t, ps)

	ticks := make(chan struct{}, 1)
	h.c.idleTick = 5 * time.Millisecond
	h.c.idleTickHook = func() {
		select {
		case ticks <- struct{}{}:
		default:
		}
	}
	h.c.Start()
	defer h.c.Stop()
	for i := 0; i < 3; i++ {
		select {
		case <-ticks:
		case <-time.After(30 * time.Second):
			t.Fatal("the idle loop did not tick")
		}
	}
	h.c.Stop()
	requireStartedOnce(t, h, a, "m0", 0)
}

// docs/howto/pause-new-work.md: a paused Automation still starts nothing; its own resume starts the member.
func TestPauseMemberWaitPausedAutomationStartsOnItsResume(t *testing.T) {
	h, ps := pauseWaitRig(t, 2)
	operatorPause(t, ps)
	a := activatePaused(t, h, twoMemberChain(h))
	if _, err := h.m.PauseAutomation(a.ID, "alice", h.get(a).Version); err != nil {
		t.Fatal(err)
	}
	operatorResume(t, ps)
	h.c.checkPauseWaits()
	requireNothingRan(t, h)

	if _, err := h.m.ResumeAutomation(a.ID, "alice", h.get(a).Version); err != nil {
		t.Fatal(err)
	}
	h.c.checkPauseWaits()
	requireStartedOnce(t, h, a, "m0", 0)
}

// docs/howto/pause-new-work.md: a held member someone runs by hand is not blocked for running.
func TestPauseMemberWaitMemberRunByHandIsLeftAlone(t *testing.T) {
	h, ps := pauseWaitRig(t, 2)
	operatorPause(t, ps)
	a := activatePaused(t, h, twoMemberChain(h))
	operatorResume(t, ps)
	h.setStatus(0, PRDRunning)
	h.c.checkPauseWaits()
	requireWaiting(t, h, a, "m0")
	requireNothingRan(t, h)

	h.setStatus(0, PRDCompleted)
	h.event(0, PRDCompleted)
	requireStartedOnce(t, h, a, "m1", 1)
}

// docs/howto/pause-new-work.md: a held member that finds its slot taken after resume becomes an ordinary slot wait.
func TestPauseMemberWaitFullSlotBecomesSlotWait(t *testing.T) {
	h, ps := pauseWaitRig(t, 4)
	a := activatePaused(t, h, h.buildEntry("e0", h.forkMembers(BranchAllMustSucceed, ""), nil))
	operatorPause(t, ps)
	h.startFork(a)
	h.forceState(a, func(a *Automation) {
		a.MaxParallel = 1
		now := time.Now()
		b1 := automationMember(a, "b1")
		b1.Status, b1.StartedAt = MemberRunning, &now
	})
	before := h.get(a).Version
	h.c.checkPauseWaits()
	if h.get(a).Version != before {
		t.Fatal("a tick while paused wrote the Automation")
	}
	operatorResume(t, ps)
	h.c.checkPauseWaits()
	if m := h.member(a, "b2"); !m.WaitingForSlot || m.Status != MemberPending {
		t.Fatalf("member=%+v, want waiting for a free slot", m)
	}
	if runs, _ := h.fake.counts(); countOf(runs, h.prdID(2)) != 0 {
		t.Fatalf("starter runs = %v, want the second branch not started yet", runs)
	}
	waiting := h.get(a).Version
	h.c.checkPauseWaits()
	if h.get(a).Version != waiting {
		t.Fatal("a later tick wrote the slot wait again")
	}

	h.setStatus(1, PRDCompleted)
	h.event(1, PRDCompleted)
	requireStartedOnce(t, h, a, "b2", 2)
}

// docs/howto/pause-new-work.md: held members start in member order, so a limit still picks the first of them.
func TestPauseMemberWaitHeldBranchesTakeSlotsInMemberOrder(t *testing.T) {
	// The second half restarts between the resume and the tick.
	for i := 0; i < 16; i++ {
		h, ps := pauseWaitRig(t, 4)
		a := activatePaused(t, h, h.buildEntry("e0", h.forkMembers(BranchAllMustSucceed, ""), nil))
		operatorPause(t, ps)
		h.startFork(a)
		h.forceState(a, func(a *Automation) { a.MaxParallel = 1 })
		operatorResume(t, ps)
		if i < 8 {
			h.c.checkPauseWaits()
		} else {
			NewCoordinator(h.m, h.c.starter).reconcile()
		}
		requireStartedOnce(t, h, a, "b1", 1)
		if m := h.member(a, "b2"); !m.WaitingForSlot || m.Status != MemberPending {
			t.Fatalf("member=%+v, want waiting for a free slot", m)
		}
		h.setStatus(1, PRDCompleted)
		h.event(1, PRDCompleted)
		requireStartedOnce(t, h, a, "b2", 2)
	}
}

// docs/howto/pause-new-work.md: a wait is dropped once the member has started or its Automation can no longer start it.
func TestPauseMemberWaitForgetsMembersThatNoLongerWait(t *testing.T) {
	for name, change := range map[string]func(*Automation){
		"blocked": func(a *Automation) { a.Status = AutomationBlocked },
		"started": func(a *Automation) { automationMember(a, "m0").Status = MemberRunning },
		"moved":   func(a *Automation) { dropCursor(a, "m0"); a.CurrentMemberID = "m1" },
	} {
		t.Run(name, func(t *testing.T) {
			h, ps := pauseWaitRig(t, 2)
			operatorPause(t, ps)
			a := activatePaused(t, h, twoMemberChain(h))
			if !h.c.pauseHolds(a.ID, "m0") {
				t.Fatal("setup: the member is not held")
			}
			h.forceState(a, change)
			h.c.checkPauseWaits()
			if h.c.pauseHolds(a.ID, "m0") {
				t.Fatal("the member is still held")
			}
			requireNothingRan(t, h)
		})
	}
}

// docs/howto/pause-new-work.md: a wait for an Automation that no longer exists is dropped.
func TestPauseMemberWaitForgetsAGoneAutomation(t *testing.T) {
	h, _ := pauseWaitRig(t, 1)
	h.c.pauseHeld = map[pauseWait]struct{}{{"gone", "m0"}: {}}
	h.c.checkPauseWaits()
	if h.c.pauseHolds("gone", "m0") {
		t.Fatal("the member is still held")
	}
}

// cancellingStarter cancels the Automation while the pause refuses the start.
type cancellingStarter struct {
	pausingStarter
	cancel func()
}

func (s cancellingStarter) Run(id string) error {
	s.cancel()
	return s.pausingStarter.Run(id)
}

// docs/howto/pause-new-work.md: a member ended while its start was refused is not put back to waiting.
func TestPauseMemberWaitLeavesAMemberEndedDuringTheRefusal(t *testing.T) {
	h, ps := pauseWaitRig(t, 2)
	a := twoMemberChain(h)
	h.c.starter = cancellingStarter{pausingStarter: pausingStarter{fakeStarter: h.fake, ps: ps}, cancel: func() {
		if _, err := h.m.CancelAutomation(a.ID, "alice", false, true, h.get(a).Version); err != nil {
			t.Fatal(err)
		}
		h.forceState(a, func(a *Automation) { automationMember(a, "m0").Status = MemberCancelled })
	}}
	operatorPause(t, ps)
	activatePaused(t, h, a)
	if got, m := h.get(a), h.member(a, "m0"); got.Status != AutomationCancelled || m.Status != MemberCancelled || pauseNotes(got) != 0 {
		t.Fatalf("status=%s member=%+v notes=%d, want cancelled and untouched", got.Status, m, pauseNotes(got))
	}
}

// docs/howto/pause-new-work.md: a held member must still be known to the tick.
func TestPauseMemberWaitHoldRecordedAfterTheWrite(t *testing.T) {
	h, ps := pauseWaitRig(t, 2)
	operatorPause(t, ps)
	a := twoMemberChain(h)
	early := false
	h.c.now = func() time.Time {
		early = early || h.c.pauseHolds(a.ID, "m0")
		return time.Now()
	}
	activatePaused(t, h, a)
	if early {
		t.Fatal("the hold was recorded before the member was written back to pending: a tick in between drops it")
	}
	if !h.c.pauseHolds(a.ID, "m0") {
		t.Fatal("the member is not held")
	}
}
