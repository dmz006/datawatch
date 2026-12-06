package autonomous

import (
	"fmt"
	"time"
)

// The verification closure holds the store's live *PRD and *Task, so each of
// its field writes goes through the store lock (see Store.WithLock).

// SetTaskStartFailureTail records the pane tail of a session that never started.
func (m *Manager) SetTaskStartFailureTail(task *Task, tail []string) {
	m.store.WithLock(func() { task.StartFailureTail = tail })
}

// SetTaskRunnerEvidence records what the runner showed when the attempt was ended.
func (m *Manager) SetTaskRunnerEvidence(task *Task, ev *RunnerEvidence) {
	m.store.WithLock(func() { task.RunnerEvidence = ev })
}

// UpdateTaskRunnerEvidence edits the recorded runner evidence in place under the lock.
func (m *Manager) UpdateTaskRunnerEvidence(task *Task, f func(ev *RunnerEvidence)) {
	m.store.WithLock(func() {
		if task.RunnerEvidence != nil {
			f(task.RunnerEvidence)
		}
	})
}

// RecordClusterWorkerBranch records the branch a cluster worker pushed and the
// repo it belongs to, only while the PRD has no branch of its own yet.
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

// RecordClusterWorkerPush adds the git_worker_pushed decision for a cluster worker's commit.
func (m *Manager) RecordClusterWorkerPush(prd *PRD, taskID, branch, sha string) {
	m.store.WithLock(func() {
		prd.Decisions = append(prd.Decisions, Decision{
			At: time.Now(), Kind: "git_worker_pushed", Actor: "autonomous",
			Note: fmt.Sprintf("task=%s branch=%s sha=%s", taskID, branch, sha),
		})
	})
}
