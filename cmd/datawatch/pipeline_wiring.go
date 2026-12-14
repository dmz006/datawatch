package main

import (
	pipelinePkg "github.com/dmz006/datawatch/internal/pipeline"
	"github.com/dmz006/datawatch/internal/session"
)

// Pipelines pin no backend, so each task takes the default in force when it starts.
func newPipelineWiring(mgr *session.Manager) (*pipelinePkg.ManagerAdapter, *pipelinePkg.Executor) {
	adapter := pipelinePkg.NewManagerAdapter(mgr, "")
	return adapter, pipelinePkg.NewExecutor(adapter, "")
}
