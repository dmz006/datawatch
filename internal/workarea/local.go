package workarea

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"sync"
)

type ProjectRecord struct {
	Dir, Repository, DefaultBranch string
}

type TaskPlace struct {
	Dir, Branch, Project string
}

// Lookups are handed in because the packages that know these answers call this one.
type Lookups struct {
	Project      func(name string) (ProjectRecord, bool)
	BaseRepo     func() string
	Task         func(prdID, taskID string) (TaskPlace, bool)
	ProjectOfDir func(dir string) (string, bool)
	SameFolder   func(a, b string) bool
}

// Fallback is a project answered with the daemon-wide repository instead of a folder of its own.
// ProjectDir is the registered folder that was passed over, empty when there is none.
type Fallback struct {
	Project, ProjectDir, Repo string
}

type Local struct {
	lookups Lookups

	mu       sync.Mutex
	answered map[string]bool
}

var _ Areas = (*Local)(nil)

// NewLocal accepts missing lookups: a small setup may know only the daemon-wide repository.
func NewLocal(lookups Lookups) *Local {
	if lookups.Project == nil {
		lookups.Project = func(string) (ProjectRecord, bool) { return ProjectRecord{}, false }
	}
	if lookups.BaseRepo == nil {
		lookups.BaseRepo = func() string { return "" }
	}
	if lookups.Task == nil {
		lookups.Task = func(string, string) (TaskPlace, bool) { return TaskPlace{}, false }
	}
	if lookups.ProjectOfDir == nil {
		lookups.ProjectOfDir = func(string) (string, bool) { return "", false }
	}
	if lookups.SameFolder == nil {
		lookups.SameFolder = func(a, b string) bool { return filepath.Clean(a) == filepath.Clean(b) }
	}
	return &Local{lookups: lookups, answered: map[string]bool{}}
}

func (l *Local) ForProject(_ context.Context, project string) (Area, error) {
	if project == "" {
		return Area{}, errors.New("work area: no project name")
	}
	record, path, fallback := l.resolve(project)
	if path == "" {
		return Area{}, fmt.Errorf("work area: project %q has no folder and no daemon-wide repository is set", project)
	}
	if fallback != nil {
		l.mu.Lock()
		l.answered[project] = true
		l.mu.Unlock()
	}
	return Area{
		Project: project,
		Repo:    record.Repository,
		Branch:  record.DefaultBranch,
		Place:   Place{Machine: MachineLocal, Path: path},
	}, nil
}

func (l *Local) resolve(project string) (ProjectRecord, string, *Fallback) {
	record, found := l.lookups.Project(project)
	if !found {
		record = ProjectRecord{}
	}
	base := l.lookups.BaseRepo()
	ownName := base != "" && filepath.Base(base) == project
	switch {
	case record.Dir != "":
		// Merges of this project run in the daemon-wide repository, even when another folder is registered.
		if ownName && !l.lookups.SameFolder(record.Dir, base) {
			return record, base, &Fallback{Project: project, ProjectDir: record.Dir, Repo: base}
		}
		return record, record.Dir, nil
	case base == "" || ownName:
		return record, base, nil
	default:
		return record, base, &Fallback{Project: project, Repo: base}
	}
}

func (l *Local) ForTask(_ context.Context, prdID, taskID string) (Area, error) {
	task, found := l.lookups.Task(prdID, taskID)
	if !found || task.Dir == "" {
		return Area{}, fmt.Errorf("work area: no folder for task %q of Automaton %q", taskID, prdID)
	}
	area := Area{
		Project: task.Project,
		Branch:  task.Branch,
		Place:   Place{Machine: MachineLocal, Path: task.Dir},
	}
	if task.Project != "" {
		if record, ok := l.lookups.Project(task.Project); ok {
			area.Repo = record.Repository
		}
	}
	return area, nil
}

// ProjectOf knows only folders of this machine.
func (l *Local) ProjectOf(_ context.Context, place Place) (string, bool) {
	if place.Machine != MachineLocal {
		return "", false
	}
	return l.lookups.ProjectOfDir(place.Path)
}

func (l *Local) FallsBack(project string) (Fallback, bool) {
	if project == "" {
		return Fallback{}, false
	}
	_, _, fallback := l.resolve(project)
	if fallback == nil {
		return Fallback{}, false
	}
	return *fallback, true
}

func (l *Local) Fallbacks() []Fallback {
	l.mu.Lock()
	names := make(map[string]bool, len(l.answered)+1)
	for name := range l.answered {
		names[name] = true
	}
	l.mu.Unlock()
	// Two folders for the daemon-wide repository's own name is worth showing before anything asks.
	if base := l.lookups.BaseRepo(); base != "" {
		names[filepath.Base(base)] = true
	}
	var out []Fallback
	for name := range names {
		if fallback, ok := l.FallsBack(name); ok {
			out = append(out, fallback)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Project < out[j].Project })
	return out
}
