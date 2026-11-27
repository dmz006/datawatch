// A plan is saved only by the current planning run, and only while the
// Automaton is still in planning. A run that waits for a pause ends when the
// Automaton is moved on, and plans nothing afterwards.
package autonomous

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
)

// crPlan starts one planning run in the background on the named entry.
func crPlan(m *Manager, entry, id string) chan error {
	done := make(chan error, 1)
	go func() {
		var err error
		if entry == "streaming" {
			_, err = m.DecomposeStreaming(id, nil)
		} else {
			_, err = m.Decompose(id)
		}
		done <- err
	}()
	return done
}

func crWait[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

func crSnapshot(t *testing.T, m *Manager, id string) *PRD {
	t.Helper()
	p, ok := m.Store().SnapshotPRD(id)
	if !ok {
		t.Fatalf("automaton %s is gone", id)
	}
	return p
}

func crAssertNoPlan(t *testing.T, m *Manager, id string, want PRDStatus) {
	t.Helper()
	got := crSnapshot(t, m, id)
	if got.Status != want || len(got.Story) != 0 {
		t.Errorf("status = %s stories = %d (first task %q), want %s with no plan", got.Status, len(got.Story), rsFirstTask(got), want)
	}
}

// Cancel does not stop a planner that is running. Whatever it ends with, the
// cancelled Automaton stays cancelled, no plan is saved and no further planner
// starts. In the lint-retry cases the plan the checks refused is the one at
// hand when the retry ends.
func TestCancelWhileAPlannerRunsSavesNoPlan(t *testing.T) {
	noOutput := func() (string, error) { return "", &OneShotNoOutputError{Msg: "ended without output"} }
	late := func() (string, error) { return rsPlanNamed("LATE-PLAN"), nil }
	for _, entry := range []string{"decompose", "streaming"} {
		for _, c := range []struct {
			name  string
			round int // the planner that runs during the cancel
			end   func() (string, error)
		}{
			{"first planner delivers", 1, late},
			{"first planner ends without output", 1, noOutput},
			{"lint retry delivers", 2, late},
			{"lint retry ends without output", 2, noOutput},
		} {
			t.Run(entry+"/"+c.name, func(t *testing.T) {
				lint := config.DecomposeLintModeOff
				if c.round == 2 {
					lint = config.DecomposeLintModeEnforce
				}
				m, api, prd, _ := rsFixture(t, lint)
				var n atomic.Int32
				running, release := make(chan struct{}), make(chan struct{})
				m.decompose = func(DecomposeRequest) (string, error) {
					switch int(n.Add(1)) {
					case c.round:
						close(running)
						<-release
						return c.end()
					case 1:
						return decomposeLintHookBadPlanJSON, nil
					}
					return rsPlanNamed("EXTRA-PLAN"), nil
				}
				done := crPlan(m, entry, prd.ID)
				crWait(t, running, "the planner")
				if err := api.Cancel(prd.ID); err != nil {
					t.Fatal(err)
				}
				close(release)
				if err := crWait(t, done, "the run"); err == nil {
					t.Error("the run reports success for a cancelled Automaton")
				}
				crAssertNoPlan(t, m, prd.ID, PRDCancelled)
				if got := int(n.Load()); got != c.round {
					t.Errorf("planners = %d, want %d: none after the cancel", got, c.round)
				}
			})
		}
	}
}

// A cancel that lands after the last answer, while the daemon checks it, still
// keeps the plan out.
func TestCancelWhileThePlanIsCheckedSavesNoPlan(t *testing.T) {
	for _, entry := range []string{"decompose", "streaming"} {
		t.Run(entry, func(t *testing.T) {
			m, _, prd, _ := rsFixture(t, config.DecomposeLintModeShadow)
			m.decompose = func(DecomposeRequest) (string, error) { return rsPlanNamed("LATE-PLAN"), nil }
			var once atomic.Bool
			// The save of the lint record is the last write before the plan
			// is stored. The hook runs under the store lock.
			m.Store().SavePRDFailHook = func(p *PRD) bool {
				if p.DecomposeLint != nil && p.Status == PRDPlanning && once.CompareAndSwap(false, true) {
					p.Status = PRDCancelled
				}
				return false
			}
			if err := crWait(t, crPlan(m, entry, prd.ID), "the run"); err == nil {
				t.Error("the run reports success for a cancelled Automaton")
			}
			if !once.Load() {
				t.Fatal("the cancel was never applied")
			}
			crAssertNoPlan(t, m, prd.ID, PRDCancelled)
		})
	}
}

// A second plan run for one Automaton makes the first one stale: it saves
// nothing, ends nothing of the second run, and records over nothing.
func TestTheEarlierOfTwoPlanRunsSavesNothing(t *testing.T) {
	for _, entry := range []string{"decompose", "streaming"} {
		for _, reach := range []string{"direct", "cancel and reset"} {
			for _, end := range []string{"delivers", "ends without output"} {
				t.Run(entry+"/"+reach+"/the earlier planner "+end, func(t *testing.T) {
					m, api, prd, _ := rsFixture(t, config.DecomposeLintModeOff)
					var n atomic.Int32
					aRun, aGo := make(chan struct{}), make(chan struct{})
					bRun, bGo := make(chan struct{}), make(chan struct{})
					m.decompose = func(req DecomposeRequest) (string, error) {
						switch n.Add(1) {
						case 1:
							close(aRun)
							<-aGo
							// A session the earlier run reports late.
							req.OnPlannerSpawned("sA-late", filepath.Join(req.ProjectDir, ".decompose-output-aaaaaaaaaaaaaaaa.json"))
							if end == "ends without output" {
								return "", &OneShotNoOutputError{Msg: "ended without output"}
							}
							return rsPlanNamed("EARLIER-PLAN"), nil
						case 2:
							req.OnPlannerSpawned("sB", filepath.Join(req.ProjectDir, ".decompose-output-bbbbbbbbbbbbbbbb.json"))
							close(bRun)
							<-bGo
							return rsPlanNamed("SECOND-PLAN"), nil
						}
						return rsPlanNamed("EXTRA-PLAN"), nil
					}
					doneA := crPlan(m, entry, prd.ID)
					crWait(t, aRun, "the first planner")
					if reach == "cancel and reset" {
						if err := api.Cancel(prd.ID); err != nil {
							t.Fatal(err)
						}
						if _, err := m.ResetToDraft(prd.ID, "operator"); err != nil {
							t.Fatal(err)
						}
						m.Store().MutatePRD(prd.ID, func(p *PRD) bool { p.Spec = "a changed spec"; return true })
					}
					doneB := crPlan(m, entry, prd.ID)
					crWait(t, bRun, "the second planner")
					close(aGo)
					if err := crWait(t, doneA, "the first run"); err == nil {
						t.Error("the earlier run reports success")
					}
					crAssertNoPlan(t, m, prd.ID, PRDPlanning)
					if got := crSnapshot(t, m, prd.ID).PlannerSessionID; got != "sB" {
						t.Errorf("planner record = %q, want the second run's sB", got)
					}
					close(bGo)
					if err := crWait(t, doneB, "the second run"); err != nil {
						t.Fatalf("second run: %v", err)
					}
					if got := crSnapshot(t, m, prd.ID); got.Status != PRDNeedsReview || rsFirstTask(got) != "SECOND-PLAN" {
						t.Errorf("status = %s task = %q, want the second run's plan", got.Status, rsFirstTask(got))
					}
					if got := n.Load(); got != 2 {
						t.Errorf("planners = %d, want 2", got)
					}
				})
			}
		}
	}
}

// A reader re-attached after a restart belongs to the run it was attached to.
// When it ends during a newer run it saves nothing and fails nothing.
func TestAnOldReaderTouchesNothingInANewRun(t *testing.T) {
	for _, end := range []string{"delivers", "ends without output", "fails", "ended by the operator"} {
		t.Run(end, func(t *testing.T) {
			m, api, prd, _ := rsFixture(t, config.DecomposeLintModeOff)
			rsInterrupted(t, m, prd, "", "") // the reader's session is "gone"
			bRun, bGo := make(chan struct{}), make(chan struct{})
			var n atomic.Int32
			m.decompose = func(req DecomposeRequest) (string, error) {
				if n.Add(1) == 1 {
					req.OnPlannerSpawned("sB", filepath.Join(req.ProjectDir, ".decompose-output-bbbbbbbbbbbbbbbb.json"))
					close(bRun)
					<-bGo
					return rsPlanNamed("SECOND-PLAN"), nil
				}
				return rsPlanNamed("EXTRA-PLAN"), nil
			}
			if err := api.Cancel(prd.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := m.ResetToDraft(prd.ID, "operator"); err != nil {
				t.Fatal(err)
			}
			done := crPlan(m, "decompose", prd.ID)
			crWait(t, bRun, "the second planner")
			switch end {
			case "delivers":
				if err := m.IngestPlannerOutputFrom(prd.ID, "gone", rsPlanNamed("EARLIER-PLAN")); err == nil {
					t.Error("the old reader's ingest reports success")
				}
			case "ends without output":
				m.FailPlanningReattachFrom(prd.ID, "gone", &OneShotNoOutputError{Msg: "ended without output"})
			case "fails":
				m.FailPlanningReattachFrom(prd.ID, "gone", errors.New("the reader timed out"))
			case "ended by the operator":
				m.FailPlanningReattachFrom(prd.ID, "gone", operatorEndedErr())
			}
			crAssertNoPlan(t, m, prd.ID, PRDPlanning)
			if got := crSnapshot(t, m, prd.ID).PlannerSessionID; got != "sB" {
				t.Errorf("planner record = %q, want the second run's sB", got)
			}
			close(bGo)
			if err := crWait(t, done, "the second run"); err != nil {
				t.Fatalf("second run: %v", err)
			}
			if got := crSnapshot(t, m, prd.ID); rsFirstTask(got) != "SECOND-PLAN" {
				t.Errorf("task = %q, want the second run's plan", rsFirstTask(got))
			}
		})
	}
}

// A round a restart carried on, waiting for the pause, ends when the Automaton
// is moved on: while still paused, and without planning after the resume.
func TestAWaitingRoundEndsWhenTheAutomatonIsMovedOn(t *testing.T) {
	for _, wait := range []string{"a recovered round", "a restarted planner"} {
		for _, action := range []string{"delete", "cancel", "reject", "cancel and reset at once"} {
			t.Run(wait+"/"+action, func(t *testing.T) {
				m, api, prd, planner := rsFixture(t, config.DecomposeLintModeEnforce)
				ps := rsPaused(t, m)
				m.SetPauseWaitPoll(300 * time.Millisecond)
				recovered := ""
				if wait == "a recovered round" {
					recovered = decomposeLintHookBadPlanJSON
				}
				rsInterrupted(t, m, prd, "", recovered)
				api.resumeRunningPRDs()
				time.Sleep(100 * time.Millisecond) // the wait has begun

				switch action {
				case "delete":
					if err := m.DeletePRD(prd.ID); err != nil {
						t.Fatal(err)
					}
				case "cancel":
					if err := api.Cancel(prd.ID); err != nil {
						t.Fatal(err)
					}
				case "reject":
					if _, err := m.Reject(prd.ID, "operator", "no"); err != nil {
						t.Fatal(err)
					}
				default:
					if err := api.Cancel(prd.ID); err != nil {
						t.Fatal(err)
					}
					if _, err := m.ResetToDraft(prd.ID, "operator"); err != nil {
						t.Fatal(err)
					}
				}
				idle := make(chan struct{})
				go func() { api.execWG.Wait(); close(idle) }()
				select {
				case <-idle:
				case <-time.After(3 * time.Second):
					t.Error("the wait did not end while the pause was on")
				}
				if _, err := ps.Resume("global", "", "operator", ""); err != nil {
					t.Fatal(err)
				}
				crWait(t, idle, "the background planning")

				if n := len(planner.calls()); n != 0 {
					t.Errorf("planner calls = %d, want 0", n)
				}
				switch action {
				case "delete":
					if p, ok := m.Store().SnapshotPRD(prd.ID); ok {
						t.Errorf("the deleted automaton is back in status %s", p.Status)
					}
				case "cancel":
					crAssertNoPlan(t, m, prd.ID, PRDCancelled)
				case "reject":
					crAssertNoPlan(t, m, prd.ID, PRDRejected)
				default:
					crAssertNoPlan(t, m, prd.ID, PRDDraft)
				}
			})
		}
	}
}

// After cancel and reset, the operator's own plan is the only planning run: it
// does not wait for the pause the ended round was waiting for.
func TestAnOperatorPlanAfterAWaitingRoundRunsOnce(t *testing.T) {
	m, api, prd, planner := rsFixture(t, config.DecomposeLintModeOff)
	ps := rsPaused(t, m)
	m.SetPauseWaitPoll(300 * time.Millisecond)
	rsInterrupted(t, m, prd, "", `{"title":"T","stories":[]}`)
	api.resumeRunningPRDs()
	time.Sleep(100 * time.Millisecond)
	if err := api.Cancel(prd.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ResetToDraft(prd.ID, "operator"); err != nil {
		t.Fatal(err)
	}
	idle := make(chan struct{})
	go func() { api.execWG.Wait(); close(idle) }()
	select {
	case <-idle:
	case <-time.After(3 * time.Second):
		t.Error("the wait did not end while the pause was on")
	}
	done := make(chan error, 1)
	go func() { _, err := api.Decompose(prd.ID); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the operator's plan: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Error("the operator's own plan waits for the pause")
	}
	if _, err := ps.Resume("global", "", "operator", ""); err != nil {
		t.Fatal(err)
	}
	crWait(t, idle, "the background planning")
	if n := len(planner.calls()); n != 1 {
		t.Errorf("planner calls = %d, want only the operator's", n)
	}
}

// Two runs share one folder for the round copy. A kill after the earlier run's
// output was moved there, before anything judged it, must not store it as the
// new run's plan.
func TestAKillAfterAnEarlierRunsOutputWasMovedPlansAgain(t *testing.T) {
	for _, entry := range []string{"decompose", "streaming"} {
		for _, reach := range []string{"direct", "cancel and reset"} {
			t.Run(entry+"/"+reach, func(t *testing.T) {
				m, api, prd, _ := rsFixture(t, config.DecomposeLintModeOff)
				c := m.Config()
				kill := t.TempDir()
				var n atomic.Int32
				aRun, aGo, aMoved, aHold := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
				bRun, bGo := make(chan struct{}), make(chan struct{})
				m.decompose = func(req DecomposeRequest) (string, error) {
					if n.Add(1) == 1 {
						req.OnPlannerSpawned("sA", filepath.Join(req.ProjectDir, ".decompose-output-aaaaaaaaaaaaaaaa.json"))
						close(aRun)
						<-aGo
						name := ".decompose-output-aaaaaaaaaaaaaaaa.json"
						if err := os.WriteFile(filepath.Join(req.ProjectDir, name), []byte(rsPlanNamed("EARLIER-PLAN")), 0o600); err != nil {
							return "", err
						}
						dir, err := ScratchDir(m.dataDir, req.PRDID)
						if err != nil {
							return "", err
						}
						RelocateProjectFile(req.ProjectDir, name, dir, decomposeOutputName)
						close(aMoved)
						<-aHold // the daemon is killed before this is judged
						return rsPlanNamed("EARLIER-PLAN"), nil
					}
					req.OnPlannerSpawned("sB", filepath.Join(req.ProjectDir, ".decompose-output-bbbbbbbbbbbbbbbb.json"))
					close(bRun)
					<-bGo
					return rsPlanNamed("SECOND-PLAN"), nil
				}
				doneA := crPlan(m, entry, prd.ID)
				crWait(t, aRun, "the first planner")
				if reach == "cancel and reset" {
					if err := api.Cancel(prd.ID); err != nil {
						t.Fatal(err)
					}
					if _, err := m.ResetToDraft(prd.ID, "operator"); err != nil {
						t.Fatal(err)
					}
				}
				doneB := crPlan(m, entry, prd.ID)
				crWait(t, bRun, "the second planner")
				close(aGo)
				crWait(t, aMoved, "the earlier output to be moved")
				rsCopyDir(t, m.dataDir, kill)

				planner := &rsPlanner{replies: []func() (string, error){func() (string, error) { return rsPlanNamed("NEW-PLAN"), nil }}}
				m2, api2 := rsBoot(t, kill, c, planner.fn)
				api2.resumeRunningPRDs()
				got := rsAwaitPlan(t, m2, api2, prd.ID)
				if task := rsFirstTask(got); task != "NEW-PLAN" {
					t.Errorf("stored task = %q, want the plan of a planner started again", task)
				}
				if calls := len(planner.calls()); calls != 1 {
					t.Errorf("planner calls = %d, want 1", calls)
				}

				close(aHold)
				if err := crWait(t, doneA, "the first run"); err == nil {
					t.Error("the earlier run reports success")
				}
				close(bGo)
				if err := crWait(t, doneB, "the second run"); err != nil {
					t.Errorf("second run: %v", err)
				}
			})
		}
	}
}

// Within one run the copy of the round that was read is still used, also after
// the next round's planner was recorded.
func TestTheRoundCopyOfThisRunIsStillRecovered(t *testing.T) {
	m, _, prd, _ := rsFixture(t, config.DecomposeLintModeEnforce)
	c := m.Config()
	kill := t.TempDir()
	var n atomic.Int32
	m.decompose = func(req DecomposeRequest) (string, error) {
		if n.Add(1) == 1 {
			return rsDeliver(t, m, req, "s1", decomposeLintHookBadPlanJSON), nil
		}
		req.OnPlannerSpawned("s2", filepath.Join(req.ProjectDir, ".decompose-output-bbbbbbbbbbbbbbbb.json"))
		rsCopyDir(t, m.dataDir, kill)
		return rsPlanNamed("KILLED-ROUND"), nil
	}
	if _, err := m.Decompose(prd.ID); err != nil {
		t.Fatal(err)
	}
	planner := &rsPlanner{replies: []func() (string, error){func() (string, error) { return rsPlanNamed("NEW-PLAN"), nil }}}
	m2, api2 := rsBoot(t, kill, c, planner.fn)
	api2.resumeRunningPRDs()
	got := rsAwaitPlan(t, m2, api2, prd.ID)
	if task := rsFirstTask(got); task != "NEW-PLAN" {
		t.Errorf("stored task = %q", task)
	}
	calls := planner.calls()
	if len(calls) != 1 || !strings.Contains(calls[0], rsFeedbackMarker) {
		t.Errorf("planner calls = %d, want one round fed the findings of the round that was read", len(calls))
	}
}

// The boot scan's own ingest can be overtaken too. When its run ends, the scan
// leaves the Automaton alone: it does not start planning again.
func TestABootIngestThatWasOvertakenStartsNoPlanner(t *testing.T) {
	m, api, prd, planner := rsFixture(t, config.DecomposeLintModeShadow)
	rsInterrupted(t, m, prd, rsPlanNamed("RECOVERED-PLAN"), "")
	var once atomic.Bool
	// Cancel and reset while the recovered plan is checked. The hook runs
	// under the store lock.
	m.Store().SavePRDFailHook = func(p *PRD) bool {
		if p.DecomposeLint != nil && p.Status == PRDPlanning && once.CompareAndSwap(false, true) {
			p.Status = PRDDraft
			m.endPlanRun(p.ID)
		}
		return false
	}
	api.resumeRunningPRDs()
	idle := make(chan struct{})
	go func() { api.execWG.Wait(); close(idle) }()
	crWait(t, idle, "the boot planning")
	if !once.Load() {
		t.Fatal("the reset was never applied")
	}
	crAssertNoPlan(t, m, prd.ID, PRDDraft)
	if n := len(planner.calls()); n != 0 {
		t.Errorf("planner calls = %d, want 0", n)
	}
}

// Queuing a restarted planner ends no run that is already planning.
func TestQueuingARestartedPlannerEndsNoRun(t *testing.T) {
	m, api, prd, _ := rsFixture(t, config.DecomposeLintModeOff)
	running, release := make(chan struct{}), make(chan struct{})
	var n atomic.Int32
	m.decompose = func(DecomposeRequest) (string, error) {
		if n.Add(1) == 1 {
			close(running)
			<-release
			return rsPlanNamed("RUNNING-PLAN"), nil
		}
		return rsPlanNamed("EXTRA-PLAN"), nil
	}
	ps := rsPaused(t, m)
	done := crPlan(m, "decompose", prd.ID) // the operator's own plan
	crWait(t, running, "the planner")
	api.execWG.Add(1)
	api.startPlanningAfterPause(prd.ID)
	close(release)
	if err := crWait(t, done, "the running plan"); err != nil {
		t.Fatalf("the running plan: %v", err)
	}
	if _, err := ps.Resume("global", "", "operator", ""); err != nil {
		t.Fatal(err)
	}
	idle := make(chan struct{})
	go func() { api.execWG.Wait(); close(idle) }()
	crWait(t, idle, "the queued restart")
	if got := crSnapshot(t, m, prd.ID); rsFirstTask(got) != "RUNNING-PLAN" || n.Load() != 1 {
		t.Errorf("task = %q planners = %d, want the running plan and 1 planner", rsFirstTask(got), n.Load())
	}
}
