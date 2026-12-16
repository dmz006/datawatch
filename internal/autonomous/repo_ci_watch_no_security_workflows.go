package autonomous

import (
	"slices"
	"time"
)

const repoCIWatchNoSecurityWorkflowsNote = "No security workflows are named (autonomous.automation.repo_ci_watch.security_workflows): this run was not checked as a security run."

func withNoSecurityWorkflowsNote(notes []TriageNote, noneNamed bool, now time.Time) []TriageNote {
	i := slices.IndexFunc(notes, func(n TriageNote) bool { return n.Text == repoCIWatchNoSecurityWorkflowsNote })
	switch {
	case noneNamed && i < 0:
		return append(slices.Clone(notes), TriageNote{At: now, Source: "repo_ci_watch", Text: repoCIWatchNoSecurityWorkflowsNote})
	case !noneNamed && i >= 0:
		return slices.Delete(slices.Clone(notes), i, i+1)
	}
	return notes
}
