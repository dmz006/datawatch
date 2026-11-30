package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
)

// The re-attached reader names the session it reads. Once a later run has
// recorded its own planner, what the old reader gets changes nothing; while its
// session is still the recorded one, its plan is stored.
func TestPlanningReattachReaderActsOnlyForTheRecordedPlanner(t *testing.T) {
	const plan = `{"title":"T","stories":[{"title":"S","tasks":[{"title":"READ-PLAN","spec":"do it"}]}]}`
	for name, c := range map[string]struct {
		recorded, state, output string
		want                    autonomouspkg.PRDStatus
		stories                 int
	}{
		"its own planner delivers":                {"st-old", "running", plan, autonomouspkg.PRDNeedsReview, 1},
		"a later run's record, a plan is read":    {"st-new", "running", plan, autonomouspkg.PRDPlanning, 0},
		"a later run's record, the session fails": {"st-new", "killed", "", autonomouspkg.PRDPlanning, 0},
	} {
		t.Run(name, func(t *testing.T) {
			useRunCapFastPoll(t)
			mux := http.NewServeMux()
			mux.HandleFunc("/api/sessions/st-old", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, `{"id":"st-old","state":%q}`, c.state)
			})
			mux.HandleFunc("/api/sessions/kill", func(http.ResponseWriter, *http.Request) {})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			pointLoopbackAt(t, srv.URL)

			dataDir, projectDir := t.TempDir(), t.TempDir()
			amgr, err := autonomouspkg.NewManager(dataDir, autonomouspkg.Config{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer amgr.Stop()
			prd, err := amgr.CreatePRD("spec", projectDir, "", "", "")
			if err != nil {
				t.Fatal(err)
			}
			amgr.Store().MutatePRD(prd.ID, func(p *autonomouspkg.PRD) bool {
				p.Status = autonomouspkg.PRDPlanning
				p.PlannerSessionID = c.recorded
				return true
			})
			out := ".decompose-output-0123456789abcdef.json"
			if c.output != "" {
				if err := os.WriteFile(filepath.Join(projectDir, out), []byte(c.output), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			reattachPlanningReader(amgr, &config.Config{DataDir: dataDir}, prd.ID, "st-old", out)

			got, ok := amgr.Store().SnapshotPRD(prd.ID)
			if !ok || got.Status != c.want || len(got.Story) != c.stories {
				t.Fatalf("record = %+v, want status %s with %d stories", got, c.want, c.stories)
			}
			if c.recorded == "st-new" && got.PlannerSessionID != "st-new" {
				t.Errorf("planner record = %q, want the later run's", got.PlannerSessionID)
			}
		})
	}
}
