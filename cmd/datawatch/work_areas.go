package main

import (
	"path/filepath"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/workarea"
)

// daemonWorkAreas reads cfg on every question, so that a project registered after start is answered.
func daemonWorkAreas(cfg *config.Config, amgr *autonomouspkg.Manager) *workarea.Local {
	return workarea.NewLocal(workarea.Lookups{
		Project: func(name string) (workarea.ProjectRecord, bool) {
			e, ok := cfg.Projects[name]
			return workarea.ProjectRecord{Dir: expandHome(e.Dir), Repository: e.Repository, DefaultBranch: e.DefaultBranch}, ok
		},
		BaseRepo:     amgr.MergeBaseRepo,
		Task:         amgr.TaskPlace,
		ProjectOfDir: amgr.ProjectOfDir,
		SameFolder:   func(a, b string) bool { return resolvedFolder(a) == resolvedFolder(b) },
	})
}

func resolvedFolder(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}
