// Dependency update status wiring: gives the daemon's MCP server the weekly
// pass's last run.

package main

import (
	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/mcp"
)

type dependencyUpdateStatusSource struct{ m *autonomouspkg.Manager }

// LastDependencyUpdateRun implements mcp.DependencyUpdateStateReader. The
// outcome stays empty until the run's Automaton ends and is reported.
func (s dependencyUpdateStatusSource) LastDependencyUpdateRun() mcp.DependencyUpdateLastRun {
	info := s.m.DependencyUpdateRun()
	out := mcp.DependencyUpdateLastRun{At: info.At, AutomatonTitle: info.AutomatonTitle}
	switch info.Outcome {
	case autonomouspkg.DependencyUpdateUpdated:
		out.Outcome = mcp.DependencyUpdateOutcomeUpdated
	case autonomouspkg.DependencyUpdateNothing:
		out.Outcome = mcp.DependencyUpdateOutcomeNothingToDo
	case autonomouspkg.DependencyUpdateNeedsAttention:
		out.Outcome = mcp.DependencyUpdateOutcomeNeedsAttention
	}
	return out
}

func wireDependencyUpdateStatus(sink interface {
	SetDependencyUpdateState(mcp.DependencyUpdateStateReader)
}, m *autonomouspkg.Manager) {
	sink.SetDependencyUpdateState(dependencyUpdateStatusSource{m: m})
}
