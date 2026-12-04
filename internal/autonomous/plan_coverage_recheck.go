package autonomous

import "encoding/json"

// planRecheck is taken before a plan change; call the result after it and before the save.
// It recomputes only an existing report whose inputs changed, so other edits invalidate nothing.
func (m *Manager) planRecheck(prdID string) (func() bool, error) {
	was, ok := m.store.SnapshotPRD(prdID)
	if !ok || was.PlanCoverage == nil {
		return func() bool { return false }, nil
	}
	settings, err := m.effectivePlanCoverage(was)
	if err != nil {
		return nil, err
	}
	before := planCoverageInputs(was.Story)
	return func() bool {
		// One at a time, so an older plan's report never replaces a newer one.
		m.planRecheckMu.Lock()
		defer m.planRecheckMu.Unlock()
		now, ok := m.store.SnapshotPRD(prdID)
		if !ok || now.PlanCoverage == nil || planCoverageInputs(now.Story) == before {
			return false
		}
		pc := m.recordPlanCoverage(now, now.Story, settings)
		prd, ok := m.store.GetPRD(prdID)
		if ok {
			m.store.WithLock(func() { prd.PlanCoverage = pc })
		}
		return ok
	}, nil
}

// planCoverageInputs encodes exactly the story and task fields that
// CheckPlanCoverageWithOptions and CheckPlanStructureWithOptions read.
func planCoverageInputs(stories []Story) string {
	type task struct {
		ID, Title, Spec, Script, Reason, ReportPath, Kind string
		DependsOn, Planned, Generated                     []string `json:",omitempty"`
		ReadOnly, DaemonRun, DaemonAdded                  bool
	}
	type story struct {
		ID, Title, Description        string
		DependsOn, Planned, Generated []string `json:",omitempty"`
		Tasks                         []task   `json:",omitempty"`
	}
	in := make([]story, len(stories))
	for i, s := range stories {
		in[i] = story{ID: s.ID, Title: s.Title, Description: s.Description,
			DependsOn: s.DependsOn, Planned: s.FilesPlanned, Generated: s.FilesGenerated}
		for _, t := range s.Tasks {
			in[i].Tasks = append(in[i].Tasks, task{ID: t.ID, Title: t.Title, Spec: t.Spec,
				Script: t.VerificationScript, Reason: t.VerificationScriptReason,
				ReportPath: t.ReportPath, Kind: string(t.Kind),
				DependsOn: t.DependsOn, Planned: t.FilesPlanned, Generated: t.FilesGenerated,
				ReadOnly: t.ReadOnly, DaemonRun: t.DaemonRun, DaemonAdded: t.DaemonAdded})
		}
	}
	b, _ := json.Marshal(in) // strings, slices and bools always encode
	return string(b)
}
