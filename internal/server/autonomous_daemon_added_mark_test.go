package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
)

// Question q-18edb8a89f6b5c5301f2, answer A: only datawatch sets the mark and an edit removes it. The
// CLI, chat and MCP surfaces all write tasks through these routes.
func TestRESTCannotSetDaemonAddedMarkAndEditsRemoveIt(t *testing.T) {
	s, mgr := liveAPIServer(t, "")
	s.autonomousMgr = newTestAPI(mgr)
	do := func(path, body string) {
		t.Helper()
		if rr := liveDo(s.handleAutonomousPRDs, http.MethodPost, path, body); rr.Code >= 300 {
			t.Fatalf("POST %s: %d %s", path, rr.Code, rr.Body.String())
		}
	}
	do("/api/autonomous/prds", `{"spec":"forge","project_dir":"`+t.TempDir()+`","daemon_added":true,"stories":[{"title":"s","tasks":[{"title":"t","spec":"t","daemon_added":true}]}]}`)
	p := mgr.Store().ListPRDs()[0]
	if len(p.Story) != 0 {
		t.Fatalf("create accepted stories: %+v", p.Story)
	}
	if err := mgr.Store().SetStories(p.ID, []autonomous.Story{{ID: "st1", Title: "s", Tasks: []autonomous.Task{{ID: "own", Title: "own", Spec: "own", DaemonAdded: true}}}}); err != nil {
		t.Fatal(err)
	}
	mgr.Store().MutatePRD(p.ID, func(p *autonomous.PRD) bool { p.Status = autonomous.PRDNeedsReview; return true })
	base := "/api/autonomous/prds/" + p.ID
	marked := func(title string) bool {
		t.Helper()
		got, _ := mgr.Store().GetPRD(p.ID)
		for _, k := range got.Story[0].Tasks {
			if strings.HasPrefix(k.Title, title) {
				return k.DaemonAdded
			}
		}
		t.Fatalf("no task %q", title)
		return false
	}
	do(base+"/add_task", `{"story_id":"st1","title":"forged","spec":"x","daemon_added":true}`)
	if marked("forged") {
		t.Error("add_task set the mark")
	}
	got, _ := mgr.Store().GetPRD(p.ID)
	forged := got.Story[0].Tasks[1].ID
	do(base+"/edit_task", `{"task_id":"`+forged+`","new_spec":"y","daemon_added":true}`)
	if marked("forged") {
		t.Error("edit_task set the mark")
	}
	do(base+"/set_task_files", `{"task_id":"`+forged+`","files":["a.txt"],"daemon_added":true}`)
	if marked("forged") {
		t.Error("set_task_files set the mark")
	}
	if !marked("own") {
		t.Fatal("seeded task carries no mark before the edit")
	}
	do(base+"/edit_task", `{"task_id":"own","new_spec":"changed","daemon_added":true}`)
	if marked("own") {
		t.Error("an edited task kept the mark")
	}
}
