package main

import (
	"log"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	profilepkg "github.com/dmz006/datawatch/internal/profile"
)

// takeWorkerBranch records the branch a cluster worker reported, with the
// repository it was pushed to, on an Automaton that has no branch yet.
func takeWorkerBranch(mgr *autonomouspkg.Manager, prd *autonomouspkg.PRD, branch string, project *profilepkg.ProjectProfile) {
	if branch == "" {
		return
	}
	if !autonomouspkg.ValidBranchName(branch) {
		log.Printf("[autonomous] prd=%s: worker reported branch %q, not a valid branch name; not taken", prd.ID, branch)
		return
	}
	var repoURL, provider, base string
	// The rollup opens its PR against this repository: cluster mode has no
	// local clone to read an origin remote from.
	if project != nil {
		repoURL, provider, base = project.Git.URL, project.Git.Provider, project.Git.Branch
	}
	mgr.RecordClusterWorkerBranch(prd, branch, repoURL, provider, base)
}
