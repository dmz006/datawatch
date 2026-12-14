package autonomous

import (
	"fmt"
	"time"
)

// The verification closure holds the store's live *PRD and *Task, so each of
// its field writes goes through the store lock (see Store.WithLock).

func (m *Manager) SetTaskStartFailureTail(task *Task, tail []string) {
	m.store.WithLock(func() { task.StartFailureTail = tail })
}

func (m *Manager) SetTaskRunnerEvidence(task *Task, ev *RunnerEvidence) {
	m.store.WithLock(func() { task.RunnerEvidence = ev })
}

func (m *Manager) UpdateTaskRunnerEvidence(task *Task, f func(ev *RunnerEvidence)) {
	m.store.WithLock(func() {
		if task.RunnerEvidence != nil {
			f(task.RunnerEvidence)
		}
	})
}

func (m *Manager) RecordClusterWorkerBranch(prd *PRD, branch, repoURL, provider, baseBranch string) {
	if branch == "" {
		return
	}
	m.store.WithLock(func() {
		if prd.Git.Branch != "" {
			return
		}
		prd.Git.Branch = branch
		if repoURL == "" {
			return
		}
		prd.Git.URL = repoURL
		prd.Git.Provider = provider
		if prd.Git.BaseBranch == "" {
			prd.Git.BaseBranch = baseBranch
		}
	})
}

func (m *Manager) RecordClusterWorkerPush(prd *PRD, taskID, branch, sha string) {
	m.store.WithLock(func() {
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "git_worker_pushed", Actor: "autonomous",
			Note: fmt.Sprintf("task=%s branch=%s sha=%s", taskID, branch, sha),
		})
	})
}
