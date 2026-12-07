package autonomous

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/statuslog"
)

// Source: docs/operations.md "Status history" (every saved change of an Automaton, story or task).
func TestEverySavePathWritesHistory(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "status-history.log")
	open := func() (*Store, *statuslog.Log) {
		t.Helper()
		s, err := NewStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		lg, err := statuslog.Open(logPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = lg.Close() })
		s.SetStatusLog(lg)
		return s, lg
	}
	s, lg := open()

	seen := map[string]int{}
	added := func(step string, level statuslog.Level, id string, want ...string) {
		t.Helper()
		es, err := lg.History(level, id, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		key := string(level) + "/" + id
		var got []string
		for _, e := range es[seen[key]:] {
			got = append(got, fmt.Sprintf("%s %s>%s", e.Type, e.OldValue, e.NewValue))
		}
		seen[key] = len(es)
		if !slices.Equal(got, want) {
			t.Fatalf("%s: %s history gained %q, want %q", step, level, got, want)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const (
		auto  = statuslog.LevelAutomaton
		story = statuslog.LevelStory
		task  = statuslog.LevelTask
	)

	p, err := s.CreatePRD("spec", t.TempDir(), "", "", "")
	must(err)
	added("CreatePRD", auto, p.ID, "created >draft")

	must(s.SetStories(p.ID, []Story{{Title: "s1", Tasks: []Task{{Title: "t1", Status: TaskPending}}}}))
	st1, t1 := p.Story[0].ID, p.Story[0].Tasks[0].ID
	added("SetStories", story, st1, "created >pending")
	added("SetStories", task, t1, "created >pending")
	added("SetStories", auto, p.ID)

	st2, err := s.AddStory(p.ID, "s2", "")
	must(err)
	added("AddStory", story, st2.ID, "created >pending")
	t2, err := s.AddTask(p.ID, st2.ID, "t2", "spec", nil)
	must(err)
	t2ID := t2.ID
	added("AddTask", task, t2ID, "created >")

	p.Status = PRDPlanning
	must(s.SavePRD(p))
	added("SavePRD", auto, p.ID, "status draft>planning")
	must(s.SavePRD(p))
	added("SavePRD with no change", auto, p.ID)
	added("SavePRD with no change", task, t1)

	must(s.CommitPRDIfRev(p.ID, p.Rev, func(p *PRD) bool { p.Status = PRDNeedsReview; return true }))
	added("CommitPRDIfRev", auto, p.ID, "status planning>needs_review")

	s.MutatePRD(p.ID, func(p *PRD) bool { p.Status = PRDApproved; return true })
	added("MutatePRD", auto, p.ID, "status needs_review>approved")

	_, err = s.MutatePRDErr(p.ID, func(p *PRD) bool { p.Story[0].Status = StoryInProgress; return true })
	must(err)
	added("MutatePRDErr", story, st1, "status pending>in_progress")

	tk, _ := s.GetTask(t1)
	tk.Status, tk.SessionID = TaskInProgress, "host-ab12"
	must(s.SaveTask(tk))
	es, err := lg.History(task, t1, 0, 0)
	must(err)
	last := es[len(es)-1]
	wantParents := []statuslog.Parent{{Level: auto, ID: p.ID}, {Level: story, ID: st1, Title: "s1"}}
	if last.Title != "t1" || last.SessionID != "host-ab12" || !slices.Equal(last.Parents, wantParents) {
		t.Fatalf("SaveTask entry: title %q session %q parents %+v", last.Title, last.SessionID, last.Parents)
	}
	added("SaveTask", task, t1, "status pending>in_progress")

	s.MutateTask(t1, func(tk *Task) { tk.Status = TaskCompleted })
	added("MutateTask", task, t1, "status in_progress>completed")

	// A plain field write is recorded by the next save, whichever it is.
	s.WithLock(func() { p.Status = PRDHeld })
	_, err = s.UpdatePRDFields(p.ID, "renamed", "")
	must(err)
	added("UpdatePRDFields", auto, p.ID, "status approved>held")

	must(s.RemoveTask(p.ID, st1, t1))
	added("RemoveTask", task, t1, "removed completed>")
	must(s.RemoveStory(p.ID, st2.ID))
	added("RemoveStory", story, st2.ID, "removed pending>")
	added("RemoveStory", task, t2ID, "removed >")
	must(s.DeletePRD(p.ID))
	added("DeletePRD", auto, p.ID, "removed held>")
	added("DeletePRD", story, st1, "removed in_progress>")

	done, err := s.CreatePRD("done", t.TempDir(), "", "", "")
	must(err)
	done.Status = PRDCompleted
	must(s.SavePRD(done))
	added("completed", auto, done.ID, "created >draft", "status draft>completed")
	_, err = s.ArchiveAutomaton(done.ID, time.Now().Add(48*time.Hour), time.Hour)
	must(err)
	must(s.RestoreFromArchive(done.ID))
	added("archive and restore", auto, done.ID)

	kept, err := s.CreatePRD("kept", t.TempDir(), "", "", "")
	must(err)
	added("CreatePRD", auto, kept.ID, "created >draft")

	// A failed history write does not lose the status change, and the next save records it.
	must(lg.Close())
	kept.Status = PRDPlanning
	must(s.SavePRD(kept))
	s, lg = open()
	reloaded, ok := s.GetPRD(kept.ID)
	if !ok || reloaded.Status != PRDPlanning {
		t.Fatalf("status change lost with a failed history write: %+v", reloaded)
	}
	must(s.SavePRD(reloaded))
	added("save after a failed history write", auto, kept.ID, "status draft>planning")

	// Records older than the history get no made-up "created" entry.
	logPath = filepath.Join(t.TempDir(), "status-history.log")
	must(lg.Close())
	s, lg = open()
	seen = map[string]int{}
	old, _ := s.GetPRD(kept.ID)
	must(s.SavePRD(old))
	added("first save of an existing record", auto, kept.ID)
	old.Status = PRDNeedsReview
	must(s.SavePRD(old))
	added("change to an existing record", auto, kept.ID, "status planning>needs_review")

	// The old single-file layout stays in use when its migration fails.
	s.rec.active = false
	legacy, err := s.CreatePRD("legacy", t.TempDir(), "", "", "")
	must(err)
	added("single file create", auto, legacy.ID, "created >draft")
	legacy.Status = PRDPlanning
	must(s.SavePRD(legacy))
	added("single file save", auto, legacy.ID, "status draft>planning")
	must(s.DeletePRD(legacy.ID))
	added("single file delete", auto, legacy.ID, "removed planning>")
}
