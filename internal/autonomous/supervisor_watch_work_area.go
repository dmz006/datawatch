package autonomous

import "github.com/dmz006/datawatch/internal/workarea"

type workAreaFallbacks interface {
	Fallbacks() []workarea.Fallback
	FallsBack(project string) (workarea.Fallback, bool)
}

func (m *Manager) supervisorWatchWorkAreaFallbacks() []SupervisorWatchFinding {
	areas, ok := m.Areas().(workAreaFallbacks)
	if !ok {
		return nil
	}
	current := map[string]workarea.Fallback{}
	for _, f := range areas.Fallbacks() {
		current[f.Project] = f
	}
	// Who was asked for is forgotten at a restart, so an open record is asked about by name.
	for _, rec := range m.supervisorWatchList() {
		if rec.Kind != SupervisorWatchWorkAreaFallback || rec.Resolved {
			continue
		}
		if f, still := areas.FallsBack(rec.Subject); still {
			current[rec.Subject] = f
		}
	}
	var out []SupervisorWatchFinding
	for project, f := range current {
		out = append(out, SupervisorWatchFinding{
			Kind:    SupervisorWatchWorkAreaFallback,
			Subject: project,
			Text:    SupervisorWatchWorkAreaFallbackText(project, f.ProjectDir, f.Repo),
		})
	}
	return out
}
