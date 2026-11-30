// An approval of a live Automation member that starts nothing is never silent,
// a replaced plan never counts as run, and the gates around both.

package autonomous

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// replacePlan replaces the stored plan of p and leaves it waiting for approval,
// without the "decompose" record a planning run writes afterwards.
func replacePlan(t *testing.T, r *approveRig, p *PRD) *PRD {
	t.Helper()
	if err := r.m.Store().SetStories(p.ID, []Story{{Title: "New", Tasks: []Task{{Title: "n", Spec: "n"}}}}); err != nil {
		t.Fatal(err)
	}
	p, _ = r.m.Store().GetPRD(p.ID)
	r.m.Store().WithLock(func() { p.Status = PRDNeedsReview })
	if err := r.m.Store().SavePRD(p); err != nil {
		t.Fatal(err)
	}
	return p
}

// settleApproval gives a wrong live event time to arrive and runs the restart pass. The
// sleep cannot fail a right result.
func settleApproval(r *approveRig, c *Coordinator, autoID string) {
	time.Sleep(300 * time.Millisecond)
	cur, _ := r.m.automations.Get(autoID)
	c.reconcileOne(cur)
	r.api.execWG.Wait()
}

func notStartedRecords(r *approveRig, id string) (notes []string) {
	p, _ := r.m.Store().SnapshotPRD(id)
	for _, d := range p.Decisions {
		if d.Kind == "approve_not_started" {
			notes = append(notes, d.Note)
		}
	}
	return notes
}

// The two approval routes: the approve command, and the Manager call a
// held-question "resume" answer makes.
var approveRoutes = map[string]func(r *approveRig, id string) error{
	"approve command": func(r *approveRig, id string) error {
		_, err := r.api.Approve(id, "operator", "")
		return err
	},
	"held answer": func(r *approveRig, id string) error {
		_, err := r.m.dispatchApprove(id, "operator", "held answer")
		return err
	},
}

func TestApproveLiveMemberThatStartsNothingIsVisible(t *testing.T) {
	plans := map[string]func(t *testing.T, r *approveRig) *PRD{
		"plan that ran": func(t *testing.T, r *approveRig) *PRD { return runEndedPRD(t, r.m) },
		"plan replaced after the run": func(t *testing.T, r *approveRig) *PRD {
			return replacePlan(t, r, runEndedPRD(t, r.m))
		},
		"plan that never ran": func(t *testing.T, r *approveRig) *PRD { return plannedPRD(t, r.m, "a") },
	}
	for route, approve := range approveRoutes {
		for plan, build := range plans {
			if route == "approve command" && plan == "plan that ran" {
				continue // it starts: TestApproveObeysAutomationGates
			}
			t.Run(route+", "+plan, func(t *testing.T) {
				r := newApproveRig(t)
				p := build(t, r)
				a, c := memberRig(t, r, p, AutomationActive, true)
				if err := approve(r, p.ID); err != nil {
					t.Fatalf("approve: %v", err)
				}
				settleApproval(r, c, a.ID)
				r.assertNotStarted(t, p.ID)
				notes := notStartedRecords(r, p.ID)
				if len(notes) != 1 || !strings.Contains(notes[0], "run the Automaton") {
					t.Errorf("approve_not_started records = %q, want one that says to run the Automaton", notes)
				}
				if !r.alerted("Automaton not running: Automaton " + p.ID) {
					t.Errorf("no not-running alert; alerts: %q", r.alerts)
				}
				if got, _ := r.m.automations.Get(a.ID); got.Status != AutomationActive {
					t.Errorf("automation = %s, want active; decisions %+v", got.Status, got.Decisions)
				}
			})
		}
	}
}

// A member the cursor is on but the Automation still holds back (stage gate,
// run slot, budget) is not started by an approval, which says the Automation
// starts it.
func TestApproveHeldBackMemberWaitsForItsAutomation(t *testing.T) {
	for route, approve := range approveRoutes {
		t.Run(route, func(t *testing.T) {
			r := newApproveRig(t)
			p := runEndedPRD(t, r.m)
			a, _ := memberRig(t, r, p, AutomationActive, true)
			if _, err := r.m.automations.Update(a.ID, 0, func(a *Automation) error {
				a.Members[0].Status, a.Members[0].StartedAt = MemberPending, nil
				a.Members[0].WaitingForStage = "build"
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := approve(r, p.ID); err != nil {
				t.Fatalf("approve: %v", err)
			}
			r.api.execWG.Wait()
			r.assertNotStarted(t, p.ID)
			notes := notStartedRecords(r, p.ID)
			if len(notes) != 1 || !strings.Contains(notes[0], "the Automation starts it") || strings.Contains(notes[0], "run the Automaton") {
				t.Errorf("records = %q, want one that leaves the start to the Automation", notes)
			}
			if !r.alerted(p.ID) {
				t.Errorf("no alert; alerts: %q", r.alerts)
			}
		})
	}
}

// A member marked running that the cursor has left is not started.
func TestApproveOffCursorRunningMemberStartsNothing(t *testing.T) {
	r := newApproveRig(t)
	p := runEndedPRD(t, r.m)
	a, _ := memberRig(t, r, p, AutomationActive, false)
	if _, err := r.m.automations.Update(a.ID, 0, func(a *Automation) error {
		started := time.Now()
		a.Members[1].Status, a.Members[1].StartedAt = MemberRunning, &started
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.approve(t, p.ID)
	r.assertNotStarted(t, p.ID)
	if notes := notStartedRecords(r, p.ID); len(notes) != 1 || !strings.Contains(notes[0], "has moved past it") {
		t.Errorf("records = %q", notes)
	}
}

// Approving before the Automation gets to a never-run member is the normal way
// to prepare it, and so is a held answer on standalone work: neither is a
// start that did not happen.
func TestApproveOutsideALiveMemberStaysQuiet(t *testing.T) {
	for route, approve := range approveRoutes {
		for name, status := range map[string]AutomationStatus{"draft Automation": AutomationDraft, "later member": AutomationActive, "standalone": ""} {
			t.Run(route+", "+name, func(t *testing.T) {
				r := newApproveRig(t)
				p := plannedPRD(t, r.m, "a")
				if status != "" {
					memberRig(t, r, p, status, false)
				}
				if err := approve(r, p.ID); err != nil {
					t.Fatalf("approve: %v", err)
				}
				r.api.execWG.Wait()
				r.assertNotStarted(t, p.ID)
				if notes := notStartedRecords(r, p.ID); len(notes) != 0 {
					t.Errorf("records = %q, want none", notes)
				}
				if r.alerted("not running") {
					t.Errorf("alerts = %q, want none", r.alerts)
				}
			})
		}
	}
}

// A replaced plan is marked as not run. It must not be read as a record saved
// before the mark existed, where an old "run" decision would prove a run.
func TestApproveReplacedPlanWithoutDecomposeRecordStartsNothing(t *testing.T) {
	r := newApproveRig(t)
	p := replacePlan(t, r, runEndedPRD(t, r.m))
	if _, ok := approveReason(p, "run"); !ok {
		t.Fatal("fixture: the old run decision is gone")
	}
	// The mark must survive the save and a later load.
	view, _ := r.m.Store().SnapshotPRD(p.ID)
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	var loaded PRD
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatal(err)
	}
	if planRan(&loaded) {
		t.Error("after a save and load the replaced plan reads as run")
	}
	r.approve(t, p.ID)
	r.assertNotStarted(t, p.ID)
}

// A reset alone, before any new plan, ends the proof of a run, also for
// stories added by hand afterwards.
func TestApproveAfterResetWithHandAddedStoriesStartsNothing(t *testing.T) {
	r := newApproveRig(t)
	p := runEndedPRD(t, r.m)
	if _, err := r.m.ResetToDraft(p.ID, "operator"); err != nil {
		t.Fatalf("ResetToDraft: %v", err)
	}
	story, err := r.m.Store().AddStory(p.ID, "By hand", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Store().AddTask(p.ID, story.ID, "n", "n", nil); err != nil {
		t.Fatal(err)
	}
	p, _ = r.m.Store().GetPRD(p.ID)
	// No decision is left to fall back on, so only the mark can answer.
	r.m.Store().WithLock(func() {
		p.Status = PRDNeedsReview
		p.Decisions = []Decision{{At: time.Now(), Kind: "run"}}
	})
	if err := r.m.Store().SavePRD(p); err != nil {
		t.Fatal(err)
	}
	r.approve(t, p.ID)
	r.assertNotStarted(t, p.ID)
}

// A record saved before plan_ran_at existed is read from its decisions.
func TestApproveOlderRecordRunProof(t *testing.T) {
	for name, c := range map[string]struct {
		kinds  []string
		starts bool
	}{
		"run is newest":    {[]string{"decompose", "approve", "run"}, true},
		"edited after run": {[]string{"decompose", "run", "edit_task"}, true},
		"planned after":    {[]string{"run", "decompose"}, false},
		"reset after":      {[]string{"run", "reset_to_draft"}, false},
		"no run":           {[]string{"template_instantiate"}, false},
		"no decisions":     {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newApproveRig(t)
			p := plannedPRD(t, r.m, "a")
			r.m.Store().WithLock(func() {
				p.PlanRanAt, p.Decisions = nil, nil
				for _, k := range c.kinds {
					p.Decisions = append(p.Decisions, Decision{At: time.Now(), Kind: k})
				}
			})
			if err := r.m.Store().SavePRD(p); err != nil {
				t.Fatal(err)
			}
			r.approve(t, p.ID)
			if !c.starts {
				r.assertNotStarted(t, p.ID)
				return
			}
			if n := r.spawned.Load(); n != 1 {
				t.Fatalf("spawned %d sessions, want 1", n)
			}
		})
	}
}
