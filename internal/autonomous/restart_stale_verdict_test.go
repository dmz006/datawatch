package autonomous

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A verdict saved for one attempt never counts for the next worker, also when
// datawatch is killed while that worker is being launched.
func TestRestartNewWorkerNeverCompletesOnEarlierVerdict(t *testing.T) {
	repo := gatesRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "foreign.txt"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	driftGit(t, repo, "add", "foreign.txt")
	driftGit(t, repo, "commit", "-m", "add foreign")
	// somebody else's uncommitted change, there before the first worker
	if err := os.WriteFile(filepath.Join(repo, "foreign.txt"), []byte("someone else\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newGatesRig(t, protectedConfig(), repo)
	r.onSpawn = func(int) { // attempt 1 commits the foreign file: file-drift block
		driftGit(t, repo, "commit", "-am", "worker 1")
	}
	m, api := r.manager(r.dataDir)
	prd, err := m.CreatePRD("spec", repo, "claude", "", EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	r.prdID = prd.ID
	_ = m.Store().SetStories(prd.ID, []Story{{Title: "S", Tasks: []Task{{Title: "T", Spec: "do it", FilesPlanned: []string{"mine.txt"}}}}})
	prd, _ = m.Store().GetPRD(prd.ID)
	off := false
	prd.ContentAutoFixEnabled = &off
	_ = m.Store().SavePRD(prd)
	first := settlePRD(t, m, api, prd.ID, r.spawn, r.verify)
	tk := first.Story[0].Tasks[0]
	t.Logf("after attempt 1: prd=%s task=%s drift=%v post_verify=%+v verification=%+v", first.Status, tk.Status, tk.ForeignFileDrift, tk.PostVerify, tk.Verification)

	if _, err := m.ApproveTask(prd.ID, tk.ID, "operator"); err != nil {
		t.Fatalf("ApproveTask: %v", err)
	}
	p, _ := m.Store().GetPRD(prd.ID)
	tk = p.Story[0].Tasks[0]
	t.Logf("after approve_task: prd=%s task=%s session=%q post_verify=%+v verification=%+v", p.Status, tk.Status, tk.SessionID, tk.PostVerify, tk.Verification)
	no := false // and, so it does not block again, the operator turns drift blocking off
	m.Store().WithLock(func() { p.Status = PRDApproved; p.BlockOnFileDrift = &no })
	_ = m.Store().SavePRD(p)

	// Attempt 2: the session record is linked (as the session-created hook does)
	// and the daemon is killed before spawn returns.
	spawn2 := func(ctx context.Context, req SpawnRequest) (SpawnResult, error) {
		m.LinkTaskSession(req.PRDID, req.TaskID, "worker-2")
		r.kill()
		return SpawnResult{SessionID: "worker-2"}, nil
	}
	settlePRD(t, m, api, prd.ID, spawn2, r.verify)

	// While the daemon is down worker 2 edits a PROTECTED file and finishes.
	gatesCommit(t, repo, "guarded.txt")
	r.verdict = func(int) VerificationResult {
		return VerificationResult{OK: false, Summary: "worker 2 did not do the task"}
	}
	got := r.restart()
	t.Logf("after restart: task=%s verifier_calls=%d spawns=%d protected_hold=%v post_verify=%+v verification=%+v",
		got.Status, r.verifies, r.spawns, got.ProtectedPathHold != nil, got.PostVerify, got.Verification)
	if got.Status == TaskCompleted && r.verifies == 0 {
		t.Errorf("worker 2 was completed on worker 1's verdict: no AI check, no protected-paths hold")
	}
}

// After a rejected attempt, a restart during the retry's launch keeps the live
// retry worker: the old rejection is not applied to it.
func TestRestartDuringRetryLaunchKeepsTheLiveWorker(t *testing.T) {
	r := newGatesRig(t, gatesConfig(), "")
	r.verdict = func(n int) VerificationResult { return VerificationResult{OK: n > 1, Summary: "first rejected"} }
	m, api := r.manager(r.dataDir)
	prd, err := m.CreatePRD("spec", "", "claude", "", EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	r.prdID = prd.ID
	_ = m.Store().SetStories(prd.ID, []Story{{Title: "S", Tasks: []Task{{Title: "T", Spec: "do it"}}}})
	prd, _ = m.Store().GetPRD(prd.ID)
	_ = m.Store().SavePRD(prd)
	n := 0
	spawn := func(ctx context.Context, req SpawnRequest) (SpawnResult, error) {
		n++
		if n == 2 { // the retry: session linked, then the daemon is killed
			m.LinkTaskSession(req.PRDID, req.TaskID, "worker-2")
			r.kill()
		}
		if n == 1 {
			return SpawnResult{SessionID: "worker-1"}, nil
		}
		return SpawnResult{SessionID: "worker-2"}, nil
	}
	settlePRD(t, m, api, prd.ID, spawn, r.verify)

	// The retry's worker is alive with its agent running.
	var killed []string
	r.wire = func(m2 *Manager) {
		m2.SetSessionAliveFn(func(id string) bool { return id == "worker-2" })
		m2.SetSessionAgentStartedFn(func(id string) bool { return id == "worker-2" })
		m2.SetSessionKillerFn(func(id, _, why string) error { killed = append(killed, id+" ("+why+")"); return nil })
		m2.SetSessionOutputFn(func(string) (string, bool) { return "still working\n", true })
	}
	r.mu.Lock()
	r.spawns = 0
	dir := r.killed
	r.mu.Unlock()
	m2, _ := r.manager(dir)
	r.wire(m2)
	p, _ := m2.Store().GetPRD(r.prdID)
	tk := p.Story[0].Tasks[0]
	t.Logf("on disk at the kill: status=%s session=%s post_verify=%+v", tk.Status, tk.SessionID, tk.PostVerify)
	m2.resetInProgressTasksForResume(p)
	tk = p.Story[0].Tasks[0]
	t.Logf("after boot recovery: status=%s session=%q adopted=%v ended=%v", tk.Status, tk.SessionID, tk.AdoptedSession, killed)
	if len(killed) > 0 {
		t.Errorf("the live retry worker was ended and the task requeued")
	}
}
