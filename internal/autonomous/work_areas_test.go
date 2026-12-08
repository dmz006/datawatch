package autonomous

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/workarea"
)

// Source: design piece 65 (work area), second design read change 5.
func TestTheManagersAreaForItsOwnProjectIsTheMergeBaseRepo(t *testing.T) {
	cfg := DefaultConfig()
	cfg.WorktreeBaseRepo = filepath.Join(t.TempDir(), "base")
	m, err := NewManager(t.TempDir(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	area, err := m.Areas().ForProject(context.Background(), filepath.Base(m.MergeBaseRepo()))
	if err != nil {
		t.Fatal(err)
	}
	if want := (workarea.Place{Machine: workarea.MachineLocal, Path: m.MergeBaseRepo()}); area.Place != want {
		t.Fatalf("place = %+v, want %+v", area.Place, want)
	}
}

// Source: design piece 65 (work area), second design read change 5: one value, set once, held by the manager.
func TestTheManagerKeepsTheAreasItIsGiven(t *testing.T) {
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	given := workarea.NewLocal(workarea.Lookups{})
	m.SetAreas(given)
	if m.Areas() != workarea.Areas(given) || (&API{M: m}).Areas() != workarea.Areas(given) {
		t.Fatal("the manager and its API do not answer the value they were given")
	}
}

// Source: design piece 65 (work area), second design read change 2: the existing lookups answer.
func TestTaskPlaceAndProjectOfDir(t *testing.T) {
	web, other := t.TempDir(), t.TempDir()
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	m.SetProjectLinkProjectsFn(func() map[string]ProjectLinkProject {
		return map[string]ProjectLinkProject{"web": {Dir: web}}
	})
	prd, err := m.Store().CreatePRD("spec", web, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Store().SetStories(prd.ID, []Story{{ID: "s1", Tasks: []Task{{ID: "t1"}, {ID: "t2", ProjectDir: other}}}}); err != nil {
		t.Fatal(err)
	}
	prd.Git.Branch = "automaton/" + prd.ID
	if err := m.Store().SavePRD(prd); err != nil {
		t.Fatal(err)
	}

	for task, dir := range map[string]string{"t1": web, "t2": other} {
		got, ok := m.TaskPlace(prd.ID, task)
		if want := (workarea.TaskPlace{Dir: dir, Branch: "automaton/" + prd.ID, Project: "web"}); !ok || got != want {
			t.Fatalf("TaskPlace(%s) = %+v %v, want %+v", task, got, ok, want)
		}
	}
	if got, ok := m.TaskPlace(prd.ID, "gone"); ok {
		t.Fatalf("unknown task answered %+v", got)
	}
	if got, ok := m.TaskPlace("gone", "t1"); ok {
		t.Fatalf("unknown Automaton answered %+v", got)
	}
	if name, ok := m.ProjectOfDir(web); !ok || name != "web" {
		t.Fatalf("ProjectOfDir(registered) = %q %v", name, ok)
	}
	if name, ok := m.ProjectOfDir(other); ok {
		t.Fatalf("ProjectOfDir(unregistered) = %q", name)
	}
}
