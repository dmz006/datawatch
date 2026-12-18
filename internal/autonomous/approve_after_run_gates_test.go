// Approve starts work only after a recorded run, keeps every start gate, and
// says why when it does not start.

package autonomous

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/pause"
)

// approveRig is an API with counting fake executors and a recording alert sink.
type approveRig struct {
	m       *Manager
	api     *API
	spawned atomic.Int32
	mu      sync.Mutex
	alerts  []string
}

func newApproveRig(t *testing.T) *approveRig {
	t.Helper()
	m, api, spawn, verify := apiFixture(t)
	r := &approveRig{m: m, api: api}
	api.spawnFn = func(ctx context.Context, req SpawnRequest) (SpawnResult, error) {
		r.spawned.Add(1)
		return spawn(ctx, req)
	}
	api.verify = verify
	m.SetAlertSink(func(n alerts.Notice) string {
		title, body := n.Text()
		r.mu.Lock()
		defer r.mu.Unlock()
		r.alerts = append(r.alerts, title+": "+body)
		return ""
	})
	return r
}

func (r *approveRig) alerted(want string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.alerts {
		if strings.Contains(a, want) {
			return true
		}
	}
	return false
}

// approve approves, waits for any executor and returns the reply.
func (r *approveRig) approve(t *testing.T, id string) *PRD {
	t.Helper()
	out, err := r.api.Approve(id, "operator", "")
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	r.api.execWG.Wait()
	p, ok := out.(*PRD)
	if !ok {
		t.Fatalf("Approve returned %T", out)
	}
	return p
}

func approveReason(p *PRD, kind string) (string, bool) {
	for i := len(p.Decisions) - 1; i >= 0; i-- {
		if p.Decisions[i].Kind == kind {
			return p.Decisions[i].Note, true
		}
	}
	return "", false
}

// assertNotStarted: nothing spawned, the record says approved (never running),
// and no executor slot is held.
func (r *approveRig) assertNotStarted(t *testing.T, id string) {
	t.Helper()
	if n := r.spawned.Load(); n != 0 {
		t.Errorf("spawned %d sessions, want 0", n)
	}
	cur, _ := r.m.Store().SnapshotPRD(id)
	if cur.Status != PRDApproved {
		t.Errorf("status = %q, want approved", cur.Status)
	}
	r.api.runMu.Lock()
	_, live := r.api.runCancels[id]
	r.api.runMu.Unlock()
	if live {
		t.Error("an executor slot is still held")
	}
}

func TestApproveNeverRanStartsNothing(t *testing.T) {
	cases := map[string]func(t *testing.T, r *approveRig) *PRD{
		"fresh plan": func(t *testing.T, r *approveRig) *PRD { return plannedPRD(t, r.m, "a", "b") },
		"fresh plan with a cancelled task": func(t *testing.T, r *approveRig) *PRD {
			p := plannedPRD(t, r.m, "a", "b")
			if _, err := r.m.CancelTask(p.ID, p.Story[0].Tasks[0].ID, "operator", "not wanted"); err != nil {
				t.Fatalf("CancelTask: %v", err)
			}
			return p
		},
		"fresh plan with a cancelled story": func(t *testing.T, r *approveRig) *PRD {
			p := plannedPRD(t, r.m, "a")
			r.m.Store().WithLock(func() { appendStory(p, "b", "b") })
			if err := r.m.Store().SavePRD(p); err != nil {
				t.Fatal(err)
			}
			if _, err := r.m.CancelStory(p.ID, p.Story[0].ID, "operator", "not wanted"); err != nil {
				t.Fatalf("CancelStory: %v", err)
			}
			return p
		},
		"task statuses say done but no run was recorded": func(t *testing.T, r *approveRig) *PRD {
			p := plannedPRD(t, r.m, "a", "b")
			p.Story[0].Tasks[0].Status = TaskCompleted
			if err := r.m.Store().SavePRD(p); err != nil {
				t.Fatal(err)
			}
			return p
		},
		"reset to draft after a run, then planned again": func(t *testing.T, r *approveRig) *PRD {
			p := runEndedPRD(t, r.m)
			if _, err := r.m.ResetToDraft(p.ID, "operator"); err != nil {
				t.Fatalf("ResetToDraft: %v", err)
			}
			if err := r.m.Store().SetStories(p.ID, []Story{{Title: "New", Tasks: []Task{{Title: "n", Spec: "n"}}}}); err != nil {
				t.Fatal(err)
			}
			p, _ = r.m.Store().GetPRD(p.ID)
			p.Status = PRDNeedsReview
			if err := r.m.Store().SavePRD(p); err != nil {
				t.Fatal(err)
			}
			return p
		},
		"planned again after a run": func(t *testing.T, r *approveRig) *PRD {
			p := runEndedPRD(t, r.m)
			if _, err := r.m.RequestRevision(p.ID, "operator", "again"); err != nil {
				t.Fatalf("RequestRevision: %v", err)
			}
			if _, err := r.m.Decompose(p.ID); err != nil {
				t.Fatalf("Decompose: %v", err)
			}
			if _, err := r.m.AcknowledgePlanCoverage(p.ID, "operator", "fine for this test"); err != nil {
				t.Fatalf("AcknowledgePlanCoverage: %v", err)
			}
			return p
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			r := newApproveRig(t)
			p := build(t, r)
			out := r.approve(t, p.ID)
			r.assertNotStarted(t, p.ID)
			if note, ok := approveReason(out, "approve_not_started"); ok {
				t.Errorf("work that never ran waits for Run as before; got a refusal record %q", note)
			}
		})
	}
}

// The decision list is capped, so the proof of a run must outlive its
// "run" decision.
func TestApproveRunProofOutlivesDecisionTrim(t *testing.T) {
	r := newApproveRig(t)
	p := runEndedPRD(t, r.m)
	r.m.Store().WithLock(func() {
		for i := 0; i < maxDecisionsPerPRD+1; i++ {
			p.Decisions = append(p.Decisions, Decision{At: time.Now(), Kind: "filler"})
		}
	})
	if err := r.m.Store().SavePRD(p); err != nil {
		t.Fatal(err)
	}
	if _, ok := approveReason(p, "run"); ok {
		t.Fatal("fixture: the run decision was not trimmed")
	}
	r.approve(t, p.ID)
	if r.spawned.Load() != 1 {
		t.Fatalf("spawned %d sessions, want 1", r.spawned.Load())
	}
}

func TestApproveAfterRunKeepsApprovalGates(t *testing.T) {
	cases := map[string]func(r *approveRig, p *PRD){
		"guided mode":        func(_ *approveRig, p *PRD) { p.GuidedModeSource = GuidedModeOperator },
		"per-story approval": func(r *approveRig, _ *PRD) { r.m.cfg.PerStoryApproval = true },
	}
	for name, gate := range cases {
		t.Run(name, func(t *testing.T) {
			r := newApproveRig(t)
			p := runEndedPRD(t, r.m)
			gate(r, p)
			if err := r.m.Store().SavePRD(p); err != nil {
				t.Fatal(err)
			}
			// A finishing executor must not be woken past a closed gate.
			out := r.approve(t, p.ID)
			r.assertNotStarted(t, p.ID)
			if note, _ := approveReason(out, "approve_not_started"); !strings.Contains(note, "waits for approval or review") {
				t.Errorf("reply reason = %q, want the waiting work named", note)
			}
		})
	}
}

func TestApproveStartThatDoesNotHappenIsVisible(t *testing.T) {
	type tc struct {
		want  string
		setup func(t *testing.T, r *approveRig, p *PRD)
	}
	cases := map[string]tc{
		"project pause": {"paused", func(t *testing.T, r *approveRig, p *PRD) {
			if _, err := pausedManager(t, r.m).Pause(pause.ScopeProject, p.ProjectDir, "freeze", "operator"); err != nil {
				t.Fatal(err)
			}
		}},
		"global pause": {"paused", func(t *testing.T, r *approveRig, _ *PRD) { pauseAll(t, pausedManager(t, r.m)) }},
		"tree busy": {"tree busy", func(t *testing.T, r *approveRig, p *PRD) {
			o := plannedPRD(t, r.m, "x")
			o.ProjectDir, o.Status = p.ProjectDir, PRDRunning
			if err := r.m.Store().SavePRD(o); err != nil {
				t.Fatal(err)
			}
		}},
		"bad model": {"model", func(_ *testing.T, _ *approveRig, p *PRD) {
			p.Story[1].Tasks[0].Backend, p.Story[1].Tasks[0].Model = claudeCodeBackendName, "anthropic/claude-x"
		}},
		"no stories": {"no stories", func(_ *testing.T, _ *approveRig, p *PRD) { p.Story = nil }},
		"task cycle": {"cycle", func(_ *testing.T, _ *approveRig, p *PRD) {
			a, b := &p.Story[0].Tasks[0], &p.Story[1].Tasks[0]
			a.DependsOn, b.DependsOn = []string{b.ID}, []string{a.ID}
		}},
		"worktree setup": {"worktree", func(t *testing.T, r *approveRig, p *PRD) {
			p.ProjectDir = ""
			r.m.cfg.WorktreeBaseRepo, r.m.cfg.WorktreeDir = t.TempDir(), t.TempDir()
		}},
		"save failure": {"forced failure", func(t *testing.T, r *approveRig, _ *PRD) {
			r.m.Store().SavePRDFailHook = func(q *PRD) bool { return q.Status == PRDRunning }
			t.Cleanup(func() { r.m.Store().SavePRDFailHook = nil })
		}},
		"no executor wired": {"no executor", func(_ *testing.T, r *approveRig, _ *PRD) { r.api.spawnFn = nil }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := newApproveRig(t)
			p := runEndedPRD(t, r.m)
			c.setup(t, r, p)
			if err := r.m.Store().SavePRD(p); err != nil {
				t.Fatal(err)
			}
			out := r.approve(t, p.ID)
			r.assertNotStarted(t, p.ID)
			note, ok := approveReason(out, "approve_not_started")
			if !ok || !strings.Contains(note, c.want) {
				t.Errorf("reply reason = %q (found %v), want it to contain %q", note, ok, c.want)
			}
			if !r.alerted(p.ID) {
				t.Errorf("no alert names the Automaton; alerts: %q", r.alerts)
			}
		})
	}
}

// A failure inside the executor, after the start, is recorded and alerted too.
func TestApproveExecutorErrorIsRecorded(t *testing.T) {
	r := newApproveRig(t)
	p := runEndedPRD(t, r.m)
	r.m.Store().SavePRDFailHook = func(q *PRD) bool {
		runs := 0
		for _, d := range q.Decisions {
			if d.Kind == "run" {
				runs++
			}
		}
		_, noted := approveReason(q, "run_failed")
		return runs > 1 && q.Status == PRDRunning && !noted
	}
	t.Cleanup(func() { r.m.Store().SavePRDFailHook = nil })
	r.approve(t, p.ID)
	r.assertNotStarted(t, p.ID)
	cur, _ := r.m.Store().SnapshotPRD(p.ID)
	if note, _ := approveReason(cur, "run_failed"); !strings.Contains(note, "forced failure") {
		t.Errorf("run_failed reason = %q", note)
	}
	if !r.alerted(p.ID) {
		t.Error("no alert for the failed run")
	}
}

// Approve replies with a copy taken before the start: the executor writes the
// stored record while the REST layer encodes the reply.
func TestApproveReturnsPreStartSnapshot(t *testing.T) {
	r := newApproveRig(t)
	p := runEndedPRD(t, r.m)
	out, err := r.api.Approve(p.ID, "operator", "")
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	for i := 0; i < 50; i++ {
		if _, err := json.Marshal(out); err != nil {
			t.Fatal(err)
		}
	}
	r.api.execWG.Wait()
	live, _ := r.m.Store().GetPRD(p.ID)
	if out.(*PRD) == live {
		t.Fatal("Approve returned the live record")
	}
	if got := out.(*PRD).Status; got != PRDApproved {
		t.Errorf("snapshot status = %q, want approved (taken before the start)", got)
	}
}

// memberRig puts p in an Automation with a live coordinator. before, when not
// empty, is an unfinished member ahead of p, so p is not reached yet.
func memberRig(t *testing.T, r *approveRig, p *PRD, status AutomationStatus, reached bool) (*Automation, *Coordinator) {
	t.Helper()
	members := []AutomationMember{{ID: "m1", PRDID: p.ID}}
	if !reached {
		first := plannedPRD(t, r.m, "x")
		members = []AutomationMember{{ID: "m0", PRDID: first.ID, OnComplete: "m1"}, {ID: "m1", PRDID: p.ID}}
	}
	a, err := r.m.CreateAutomation(AutomationInput{Name: "c", Members: members}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.automations.Update(a.ID, 0, func(a *Automation) error {
		started := time.Now()
		a.Status, a.StartedAt = status, &started
		cursor := "m0"
		if reached {
			cursor = "m1"
		}
		a.Members[0].Status, a.Members[0].StartedAt = MemberRunning, &started
		a.CurrentMemberID, a.ActiveCursors = cursor, []string{cursor}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	c := NewCoordinator(r.m, r.api)
	c.Start()
	t.Cleanup(c.Stop)
	c.SetReady()
	return a, c
}

func TestApproveObeysAutomationGates(t *testing.T) {
	for name, c := range map[string]struct {
		status  AutomationStatus
		reached bool
		want    string
	}{
		"paused Automation, member not reached": {AutomationPaused, false, "is paused"},
		"active Automation, member not reached": {AutomationActive, false, "has not started this member"},
		"paused Automation, live member":        {AutomationPaused, true, "is paused"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newApproveRig(t)
			p := runEndedPRD(t, r.m)
			a, coord := memberRig(t, r, p, c.status, c.reached)
			out := r.approve(t, p.ID)
			r.assertNotStarted(t, p.ID)
			if note, _ := approveReason(out, "approve_not_started"); !strings.Contains(note, c.want) {
				t.Errorf("reason = %q, want %q", note, c.want)
			}
			// The approval is not a failed run: neither the live event nor
			// the restart pass blocks the Automation. The sleep only gives a
			// wrong event time to arrive; it cannot fail a right result.
			time.Sleep(300 * time.Millisecond)
			cur, _ := r.m.automations.Get(a.ID)
			coord.reconcileOne(cur)
			got, _ := r.m.automations.Get(a.ID)
			if got.Status != c.status {
				t.Errorf("automation = %s, want %s; decisions %+v", got.Status, c.status, got.Decisions)
			}
			r.api.execWG.Wait()
			r.assertNotStarted(t, p.ID)
		})
	}

	t.Run("active Automation, live member starts and completes it", func(t *testing.T) {
		r := newApproveRig(t)
		p := runEndedPRD(t, r.m)
		a, _ := memberRig(t, r, p, AutomationActive, true)
		completed := make(chan struct{}, 1)
		r.m.SetAuditFn(func(action string, details map[string]any) {
			if got, _ := r.m.automations.Get(a.ID); action == "automation_advance" && details["from"] == "m1" && got.Status == AutomationCompleted {
				select {
				case completed <- struct{}{}:
				default:
				}
			}
		})
		r.approve(t, p.ID)
		if r.spawned.Load() != 1 {
			t.Fatalf("spawned %d sessions, want 1", r.spawned.Load())
		}
		pollUntil(t, 5*time.Second, "the Automation completes", func() bool {
			got, _ := r.m.automations.Get(a.ID)
			return got.Status == AutomationCompleted
		})
		// The membership release runs after the status is saved, and this audit is emitted after it.
		select {
		case <-completed:
		case <-time.After(5 * time.Second):
			t.Fatal("the completion was not audited")
		}
		got, _ := r.m.automations.Get(a.ID)
		for _, d := range got.Decisions {
			if d.Kind == "blocked" {
				t.Errorf("the Automation was blocked: %s", d.Note)
			}
		}
	})
}
