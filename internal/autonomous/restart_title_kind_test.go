package autonomous

// A daemon restart while an Automaton is in planning keeps its title and the
// title's kind: a typed title survives every way the restart carries planning
// on, and a restart never turns a planned title into a typed one. Each case
// starts a second manager from a copy of the data folder and reads the result
// back with a third, so only what was on disk counts.

import (
	"context"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
)

// rtkTitles are the titles a record can hold when the restart comes. Every
// planner answer in these tests names the plan "Ship it".
var rtkTitles = []struct {
	name, title, kind, wantTitle, wantKind string
}{
	{"typed", "Operator typed name", TitleKindTyped, "Operator typed name", TitleKindTyped},
	{"planned", "Earlier plan name", TitleKindPlanned, "Ship it", TitleKindPlanned},
	{"untitled", "", "", "Ship it", TitleKindPlanned},
	{"saved before title_kind", "Old record title", "", "Ship it", TitleKindPlanned},
}

// rtkSetTitle gives prd its starting title: a typed one the way a person sets
// it, any other as the stored record holds it.
func rtkSetTitle(t *testing.T, m *Manager, id, title, kind string) {
	t.Helper()
	if kind == TitleKindTyped {
		if _, err := m.EditPRDFields(id, title, "", "operator"); err != nil {
			t.Fatalf("EditPRDFields: %v", err)
		}
		return
	}
	m.Store().MutatePRD(id, func(p *PRD) bool {
		p.Title, p.TitleKind = title, kind
		return true
	})
}

func rtkCheckOnDisk(t *testing.T, dir, id, wantTitle, wantKind string) {
	t.Helper()
	m, err := NewManager(dir, DefaultConfig(), nil)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	p, ok := m.Store().GetPRD(id)
	if !ok {
		t.Fatalf("PRD %s not found after reload", id)
	}
	if p.Title != wantTitle || p.TitleKind != wantKind {
		t.Errorf("stored title = %q (kind %q), want %q (kind %q)", p.Title, p.TitleKind, wantTitle, wantKind)
	}
}

func TestRestartDuringPlanningKeepsTitleAndKind(t *testing.T) {
	paths := []struct {
		name, lint, consumed string
		alive                bool
		wantPlannerCalls     int
	}{
		{name: "finished output recovered", lint: config.DecomposeLintModeOff, consumed: decomposeLintHookGoodPlanJSON},
		{name: "planner started again", lint: config.DecomposeLintModeOff, wantPlannerCalls: 1},
		{name: "recovered round needs another round", lint: config.DecomposeLintModeEnforce, consumed: decomposeLintHookBadPlanJSON, wantPlannerCalls: 1},
		{name: "reader re-attached", lint: config.DecomposeLintModeOff, alive: true},
	}
	for _, path := range paths {
		for _, tc := range rtkTitles {
			t.Run(path.name+"/"+tc.name, func(t *testing.T) {
				m, _, prd, _ := rsFixture(t, path.lint)
				rtkSetTitle(t, m, prd.ID, tc.title, tc.kind)
				rsInterrupted(t, m, prd, "", path.consumed)
				atKill := t.TempDir()
				rsCopyDir(t, m.dataDir, atKill)

				planner := &rsPlanner{}
				m2, err := NewManager(atKill, m.Config(), planner.fn)
				if err != nil {
					t.Fatalf("restart: %v", err)
				}
				api2 := NewAPI(m2)
				drainOnCleanup(t, m2, api2)
				m2.SetSessionKillerFn(func(string, string, string) error { return nil })
				m2.SetDecomposeSessionsFn(func(string) []string {
					if path.alive {
						return []string{"gone"}
					}
					return nil
				})
				attached := make(chan string, 1)
				m2.SetPlanningReattachFn(func(_, sessionID, _ string) { attached <- sessionID })

				api2.resumeRunningPRDs()

				if path.alive {
					select {
					case sessionID := <-attached:
						// What was on disk is unchanged until the planner delivers.
						rtkCheckOnDisk(t, atKill, prd.ID, tc.title, tc.kind)
						if err := m2.IngestPlannerOutputFrom(prd.ID, sessionID, decomposeLintHookGoodPlanJSON); err != nil {
							t.Fatalf("IngestPlannerOutputFrom: %v", err)
						}
					case <-time.After(10 * time.Second):
						t.Fatal("no reader was attached to the live planner")
					}
				}
				rsWaitStatus(t, m2, prd.ID, PRDNeedsReview)
				if err := api2.WaitIdle(10 * time.Second); err != nil {
					t.Fatal(err)
				}
				if n := len(planner.calls()); n != path.wantPlannerCalls {
					t.Errorf("planner calls after the restart = %d, want %d", n, path.wantPlannerCalls)
				}
				rtkCheckOnDisk(t, atKill, prd.ID, tc.wantTitle, tc.wantKind)
			})
		}
	}
}

// The title is saved in the same write as the plan, so a kill during the plan
// review that follows leaves the final title and kind on disk.
func TestKillDuringPlanReviewKeepsTitleAndKind(t *testing.T) {
	for _, tc := range rtkTitles {
		t.Run(tc.name, func(t *testing.T) {
			m, _, prd, _ := rsFixture(t, config.DecomposeLintModeOff)
			rtkSetTitle(t, m, prd.ID, tc.title, tc.kind)
			c := m.Config()
			c.PlanReviewMode = PlanReviewModeWarn
			m.SetConfig(c)
			atKill := t.TempDir()
			m.SetPlanReview(func(_ context.Context, _ PlanReviewRequest) (PlanReviewVerdict, error) {
				rsCopyDir(t, m.dataDir, atKill) // the daemon is killed here
				return PlanReviewVerdict{Ok: true, Summary: "fine"}, nil
			})
			if _, err := m.Decompose(prd.ID); err != nil {
				t.Fatal(err)
			}
			rtkCheckOnDisk(t, atKill, prd.ID, tc.wantTitle, tc.wantKind)
		})
	}
}
