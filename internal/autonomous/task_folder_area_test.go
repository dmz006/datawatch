package autonomous

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/workarea"
)

type taskFolderAreas struct {
	folder string
	asked  [][2]string
}

func (a *taskFolderAreas) ForProject(context.Context, string) (workarea.Area, error) {
	return workarea.Area{}, nil
}

func (a *taskFolderAreas) ForTask(_ context.Context, prdID, taskID string) (workarea.Area, error) {
	a.asked = append(a.asked, [2]string{prdID, taskID})
	return workarea.Area{Place: workarea.Place{Machine: workarea.MachineLocal, Path: a.folder}}, nil
}

func (a *taskFolderAreas) ProjectOf(context.Context, workarea.Place) (string, bool) {
	return "", false
}

// Source: design card B3-09 task 8 (a task's folder is asked of the work area); card B3-54T.
func TestTaskFolderIsAskedOfTheWorkArea(t *testing.T) {
	m, prd, task, _ := scriptGateFixture(t, "", "", 30)
	areas := &taskFolderAreas{folder: "/answered/by/the/work/area"}
	m.SetAreas(areas)

	if got := m.TaskFolder(prd, task); got != areas.folder {
		t.Fatalf("TaskFolder = %q, want %q", got, areas.folder)
	}
	if want := [2]string{prd.ID, task.ID}; len(areas.asked) != 1 || areas.asked[0] != want {
		t.Fatalf("work area was asked %v, want only %v", areas.asked, want)
	}
}

// Source: design card B3-09 task 8 (the daemon-run final gate works in the folder the work area answers); card B3-54T.
func TestAFinalGateRunsInTheFolderTheWorkAreaAnswers(t *testing.T) {
	const script = ".datawatch/verify/gate.sh"
	m, prd, task, _ := scriptGateFixture(t, script, "", 30)
	other := t.TempDir()
	if err := os.MkdirAll(filepath.Join(other, ".datawatch", "verify"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(other, script), []byte("echo ran in the answered folder\n"), 0o755); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	m.SetAreas(&taskFolderAreas{folder: other})

	if err := runScriptGate(t, m, prd, task); err != nil {
		t.Fatalf("executeOne: %v", err)
	}
	if got, _ := reloadedTask(t, m, prd.ID, task.ID); got.Status != TaskCompleted {
		t.Fatalf("status = %q, want %q", got.Status, TaskCompleted)
	}
	readGateReport(t, other)
}

// Source: card B3-54T (behaviour does not change: each task keeps the folder it gets today, with no fallback).
func TestTaskFolderEqualsResolveTaskProjectDirAndRecordsNoFallback(t *testing.T) {
	root := t.TempDir()
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	stored := func(projectDir string, task Task) (*PRD, *Task) {
		t.Helper()
		prd, err := m.CreatePRD("spec", projectDir, "", "", "")
		if err != nil {
			t.Fatalf("CreatePRD: %v", err)
		}
		if err := m.Store().SetStories(prd.ID, []Story{{Title: "s", Tasks: []Task{task}}}); err != nil {
			t.Fatalf("SetStories: %v", err)
		}
		prd, _ = m.Store().GetPRD(prd.ID)
		return prd, &prd.Story[0].Tasks[0]
	}
	cases := []struct {
		name, automatonDir string
		task               Task
		empty              bool
	}{
		{name: "own project folder", automatonDir: root, task: Task{Title: "t", ProjectDir: root + "//own"}},
		{name: "own work tree", automatonDir: root, task: Task{Title: "t", WorktreePath: filepath.Join(root, "tree")}},
		{name: "the Automaton's folder", automatonDir: root, task: Task{Title: "t"}},
		{name: "no folder anywhere", task: Task{Title: "t"}, empty: true},
	}
	check := func(wiring string) {
		for _, c := range cases {
			prd, task := stored(c.automatonDir, c.task)
			want := ResolveTaskProjectDir(prd, task)
			if (want == "") != c.empty {
				t.Fatalf("%s, %s: setup gives %q", wiring, c.name, want)
			}
			if got := m.TaskFolder(prd, task); got != want {
				t.Errorf("%s, %s: TaskFolder = %q, want %q", wiring, c.name, got, want)
			}
		}
	}

	check("nothing wired")

	base := t.TempDir()
	// Every task names a project with no folder, so that asking for its project would be recorded as a fallback.
	local := workarea.NewLocal(workarea.Lookups{
		BaseRepo: func() string { return base },
		Project:  func(string) (workarea.ProjectRecord, bool) { return workarea.ProjectRecord{}, false },
		Task: func(prdID, taskID string) (workarea.TaskPlace, bool) {
			place, ok := m.TaskPlace(prdID, taskID)
			place.Project = "no-folder"
			return place, ok
		},
	})
	m.SetAreas(local)
	before := len(local.Fallbacks())
	check("with a daemon-wide repository")
	if after := local.Fallbacks(); len(after) != before {
		t.Errorf("Fallbacks = %v, want %d as before", after, before)
	}

	outside := &PRD{ID: "not-in-the-store", ProjectDir: root}
	if got := m.TaskFolder(outside, &Task{ID: "x"}); got != "" {
		t.Errorf("a record that is not stored got %q, want none", got)
	}
}
