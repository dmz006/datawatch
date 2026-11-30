package autonomous

import (
	"sync"
	"testing"
	"time"
)

// startAttempt is what the executor does to a requeued task when it starts the
// replacement worker, before the new session has its id.
func startAttempt(m *Manager, task *Task) {
	m.store.WithLock(func() { task.Status = TaskInProgress; task.SessionID = "" })
}

func assertNewAttemptKept(t *testing.T, m *Manager, task *Task) {
	t.Helper()
	var status TaskStatus
	m.store.WithLock(func() { status = task.Status })
	if status != TaskInProgress {
		t.Errorf("status=%s, want in_progress: the older boot pass wrote over the new attempt", status)
	}
}

// Both boot passes run at start. The resume pass goes first and its executor
// starts a new attempt: the other pass must then leave that Automaton alone.
func TestBootReconcileLeavesWhatTheResumePassTook(t *testing.T) {
	m, prd, _ := downPRD(t, TaskVerifying, true, map[string]string{"sess-w": "user@host:~/p$ "})
	task := &prd.Story[0].Tasks[0]
	m.resetInProgressTasksForResume(prd)
	startAttempt(m, task)
	m.reconcileStuckTasks()
	assertNewAttemptKept(t, m, task)
}

// The other pass goes first and is still ending the old shell when the resume
// pass comes: the new attempt must start after it, not under it.
func TestBootResumeWaitsForARunningReconcile(t *testing.T) {
	m, prd, _ := downPRD(t, TaskVerifying, true, map[string]string{"sess-w": "user@host:~/p$ "})
	task := &prd.Story[0].Tasks[0]
	ending, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	m.SetSessionKillerFn(func(string, string, string) error {
		once.Do(func() {
			close(ending)
			<-release
		})
		return nil
	})
	reconciled, resumed := make(chan struct{}), make(chan struct{})
	go func() { defer close(reconciled); m.reconcileStuckTasks() }()
	select {
	case <-ending:
	case <-time.After(20 * time.Second):
		t.Fatal("the reconcile pass never reached the old shell")
	}
	go func() { defer close(resumed); m.resetInProgressTasksForResume(prd); startAttempt(m, task) }()
	select {
	case <-resumed: // before the fix: it overtakes the pass in flight
	case <-time.After(5 * time.Second):
	}
	close(release)
	<-reconciled
	<-resumed
	assertNewAttemptKept(t, m, task)
}
