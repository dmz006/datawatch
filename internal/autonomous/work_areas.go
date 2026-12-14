package autonomous

import (
	"context"

	"github.com/dmz006/datawatch/internal/workarea"
)

func (m *Manager) SetAreas(a workarea.Areas) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.areas = a
}

// Areas falls back to the merge base repo alone, so that a setup that wires nothing keeps today's answer.
func (m *Manager) Areas() workarea.Areas {
	m.mu.Lock()
	given := m.areas
	m.mu.Unlock()
	if given != nil {
		return given
	}
	return workarea.NewLocal(workarea.Lookups{BaseRepo: m.MergeBaseRepo, Task: m.TaskPlace})
}

// TaskPlace reads a snapshot because it may be asked while the executor writes the record.
func (m *Manager) TaskPlace(prdID, taskID string) (workarea.TaskPlace, bool) {
	prd, ok := m.store.SnapshotPRD(prdID)
	if !ok {
		return workarea.TaskPlace{}, false
	}
	task := lookupTask(prd, taskID)
	if task == nil {
		return workarea.TaskPlace{}, false
	}
	project, _ := m.EffectiveProject(prdID)
	return workarea.TaskPlace{Dir: ResolveTaskProjectDir(prd, task), Branch: prd.Git.Branch, Project: project}, true
}

// SameResolvedFolder compares link targets, because a project may be registered through a link.
func SameResolvedFolder(a, b string) bool { return evalOrClean(a) == evalOrClean(b) }

func (m *Manager) ProjectOfDir(dir string) (string, bool) {
	name, _ := ResolveAutomatonProject(&PRD{ProjectDir: dir}, nil, nil, m.configuredProjectDirs())
	return name, name != ""
}

// TaskFolder asks the work area, so that the task-folder read has one door.
func (m *Manager) TaskFolder(prd *PRD, t *Task) string {
	if m == nil || prd == nil || t == nil {
		return ""
	}
	area, err := m.Areas().ForTask(context.Background(), prd.ID, t.ID)
	if err != nil {
		return ""
	}
	return area.Place.Path
}
