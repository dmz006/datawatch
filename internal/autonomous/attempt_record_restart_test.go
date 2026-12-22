// Source for every test here: docs/howto/failed-attempt-cost.md, "Reading the attempt record".
package autonomous

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func stopRecord() TaskAttempt {
	exit := 7
	return TaskAttempt{Number: 1, Kind: "note", Outcome: "cancelled", EndReason: "daemon_restart",
		SessionID: "sess-gone", TmuxSession: "dw-gone", EndedAt: time.Now(),
		Backend: "claude-code", Model: "sonnet", Effort: EffortThorough, Escalated: true,
		BackendReason: "operator pinned", Resumed: true, ResumeReason: "fits",
		WorkerProfile: "go", WorkerRole: "implementer", ProfileFallbackReason: "no profile",
		StartupTokens: 900, StartupTokenSource: StartupTokenSourceEstimated,
		QueueWaitSeconds: 4, VerifySeconds: 5, SnapshotRef: "refs/x", ChangedFiles: []string{"a.go"},
		RunnerExitStatus: &exit, RunnerLastOutput: []string{"tail"}, RunnerProcesses: []string{"pi"},
		MemoryKilled: true, PeakMemoryMB: 30, CeilingMB: 20, KilledProcess: "gcc",
		FailureCategory: "infra", FailureSummary: "executor stopped", EndDetail: "executor stopped"}
}

func interruptedTask(status TaskStatus) Task {
	lt := launchedTask(status)
	lt.Attempts = []TaskAttempt{stopRecord()}
	return lt
}

func TestAttemptRecordStopThenPassedIsOneRecord(t *testing.T) {
	m := restartManager(t)
	prd := storedTask(t, m, interruptedTask(TaskVerifying))
	task := &prd.Story[0].Tasks[0]
	old := task.Attempts[0]
	m.ConsumeVerifierResult(prd.ID, task.ID, VerificationResult{OK: true, Summary: "ok"})
	assertAttempts(t, task, passedWant)
	got := task.Attempts[0]
	if !got.EndedAt.After(*task.StartedAt) || got.DurationSeconds < 59 {
		t.Fatalf("final end = %+v", got)
	}
	want := old
	want.Kind, want.Outcome, want.EndReason = got.Kind, "passed", "completed"
	want.FailureCategory, want.FailureSummary, want.EndDetail = "", "", ""
	want.StartedAt, want.EndedAt, want.DurationSeconds = got.StartedAt, got.EndedAt, got.DurationSeconds
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("record = %+v\nwant %+v", got, want)
	}
}

func TestAttemptRecordStopThenFailedVerdictKeepsCounters(t *testing.T) {
	end := func(lt Task) *Task {
		m := restartManager(t)
		prd := storedTask(t, m, lt)
		task := &prd.Story[0].Tasks[0]
		m.ConsumeVerifierResult(prd.ID, task.ID, VerificationResult{Summary: "tests fail"})
		assertAttempts(t, task, outcomeWant{"failed", "verifier", "check_refused"})
		return task
	}
	folded, control := end(interruptedTask(TaskVerifying)), end(launchedTask(TaskVerifying))
	assertSameCounters(t, folded, control)
	if folded.Attempts[0].Number != 1 || folded.Attempts[0].SessionID != "sess-gone" {
		t.Fatalf("record = %+v", folded.Attempts[0])
	}
}

func assertSameCounters(t *testing.T, got, want *Task) {
	t.Helper()
	g := []any{got.EscalationFailures, got.AttemptsTotal, len(bookedAttempts(got)), got.AttemptNotBefore == nil}
	w := []any{want.EscalationFailures, want.AttemptsTotal, len(bookedAttempts(want)), want.AttemptNotBefore == nil}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("failures, total, booked, no back-off = %v, want %v as with no restart record", g, w)
	}
}

func adoptedRun(stopped bool, verify func(n int) VerificationResult) outcomeRun {
	started := time.Now().Add(-time.Minute)
	task := Task{Status: TaskInProgress, SessionID: "sess-gone", AdoptedSession: true, StartedAt: &started, AttemptsTotal: 1}
	if stopped {
		task.Attempts = []TaskAttempt{stopRecord()}
	}
	return outcomeRun{
		task:  task,
		setup: func(m *Manager) { newFakeSessions("sess-gone").wire(m) },
		verify: func(n int, _ *Manager, _ *PRD, _ *Task) (VerificationResult, error) {
			return verify(n), nil
		},
	}
}

func TestAttemptRecordStopThenAdoptedWorkerFailsIsOneBookedRecord(t *testing.T) {
	verify := func(n int) VerificationResult { return VerificationResult{OK: n > 1, Summary: "tests fail"} }
	folded, _ := adoptedRun(true, verify).run(t)
	control, _ := adoptedRun(false, verify).run(t)
	want := []outcomeWant{{"failed", "verifier", "adopted_then_failed"}, passedWant}
	assertAttempts(t, folded, want...)
	assertAttempts(t, control, want...)
	assertSameCounters(t, folded, control)
	if folded.EscalationFailures != 1 || folded.Attempts[1].Number != 2 {
		t.Fatalf("failures = %d, records = %+v", folded.EscalationFailures, folded.Attempts)
	}
}

func TestAttemptRecordNewLaunchAfterStopIsASecondRecord(t *testing.T) {
	task, spawns := outcomeRun{task: Task{Attempts: []TaskAttempt{stopRecord()}}}.run(t)
	if spawns != 1 {
		t.Fatalf("spawns = %d, want 1", spawns)
	}
	assertAttempts(t, task, outcomeWant{"cancelled", "", "daemon_restart"}, passedWant)
}

func TestAttemptRecordEarlierLaunchOfSameSessionIsNotRewritten(t *testing.T) {
	m := restartManager(t)
	lt := interruptedTask(TaskVerifying)
	lt.Attempts[0].EndedAt = lt.StartedAt.Add(-time.Second)
	prd := storedTask(t, m, lt)
	task := &prd.Story[0].Tasks[0]
	m.ConsumeVerifierResult(prd.ID, task.ID, VerificationResult{OK: true, Summary: "ok"})
	assertAttempts(t, task, outcomeWant{"cancelled", "", "daemon_restart"}, passedWant)
}

func TestAttemptRecordStopThenWorkerGoneAtBoot(t *testing.T) {
	for name, boot := range map[string]func(*Manager, *PRD){
		"resume":    func(m *Manager, p *PRD) { m.resetInProgressTasksForResume(p) },
		"reconcile": func(m *Manager, _ *PRD) { m.reconcileStuckTasks() },
	} {
		t.Run(name, func(t *testing.T) {
			m := restartManager(t)
			prd := storedTask(t, m, interruptedTask(TaskInProgress))
			boot(m, prd)
			got, _ := m.Store().GetPRD(prd.ID)
			task := &got.Story[0].Tasks[0]
			assertAttempts(t, task, outcomeWant{"cancelled", "", "worker_lost"})
			if task.Attempts[0].Number != 1 || task.Attempts[0].SessionID != "sess-gone" || task.EscalationFailures != 0 {
				t.Fatalf("record = %+v, failures = %d", task.Attempts[0], task.EscalationFailures)
			}
		})
	}
}

func TestAttemptRecordStopThenTerminalLostAtBootIsTheHoldsRecord(t *testing.T) {
	hold := func(lt Task) *Task {
		m := restartManager(t)
		prd := storedTask(t, m, lt)
		task := &prd.Story[0].Tasks[0]
		if err := m.holdForLostTerminal(context.Background(), prd, task, attemptRun{}, ErrWorkerTerminalLost); err != nil {
			t.Fatal(err)
		}
		assertAttempts(t, task, outcomeWant{"failed", "", "session_died"})
		return task
	}
	folded := hold(interruptedTask(TaskInProgress))
	assertSameCounters(t, folded, hold(launchedTask(TaskInProgress)))
	if !strings.Contains(folded.ReviewSummary.Text, "session_died") || strings.Contains(folded.ReviewSummary.Text, "daemon_restart") {
		t.Fatalf("report = %s", folded.ReviewSummary.Text)
	}
}

func TestAttemptRecordStopThenAdoptedTerminalLost(t *testing.T) {
	o := adoptedRun(true, func(int) VerificationResult { return VerificationResult{OK: true} })
	o.setup = func(m *Manager) {
		f := newFakeSessions("sess-gone")
		f.waitErr = ErrWorkerTerminalLost
		f.wire(m)
	}
	task, _ := o.run(t)
	assertAttempts(t, task, outcomeWant{"failed", "", "adopted_then_failed"})
}

func TestAttemptRecordStoppedTwiceIsOneRecord(t *testing.T) {
	m := restartManager(t)
	waiting := make(chan struct{}, 1)
	newFakeSessions("sess-gone").wire(m)
	m.SetSessionWaitFn(func(ctx context.Context, _ AdoptedWait) error {
		waiting <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	})
	lt := interruptedTask(TaskInProgress)
	lt.AdoptedSession = true
	prd := storedTask(t, m, lt)
	m.Store().WithLock(func() { prd.Status = PRDApproved })
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	go func() { <-waiting; cancel() }()
	if err := m.Run(ctx, prd.ID, nil, nil); err != nil {
		t.Logf("Run returned: %v", err)
	}
	got, _ := m.Store().GetPRD(prd.ID)
	task := &got.Story[0].Tasks[0]
	assertAttempts(t, task, outcomeWant{"cancelled", "", "daemon_restart"})
	a := task.Attempts[0]
	if a.Number != 1 || a.Backend != "claude-code" || a.StartupTokens != 900 || a.EndDetail != "executor stopped while the attempt was running" {
		t.Fatalf("record = %+v", a)
	}
}

func TestAttemptRecordStopAfterFoldAddsNothing(t *testing.T) {
	m := restartManager(t)
	prd := storedTask(t, m, interruptedTask(TaskVerifying))
	task := &prd.Story[0].Tasks[0]
	run := attemptRun{SessionID: "sess-gone", Adopted: true, AttemptsBefore: 1}
	m.recordFailedAttempt(context.Background(), prd, task, run,
		attemptFailure{Outcome: "failed", EndReason: "verifier_failed", Check: "verifier"})
	m.recordInterruptedAttempt(prd, task, run)
	assertAttempts(t, task, outcomeWant{"failed", "verifier", "adopted_then_failed"})
}

func TestAttemptRecordRetryTextNamesTheInterruptedLaunchOnce(t *testing.T) {
	m := restartManager(t)
	prd := storedTask(t, m, interruptedTask(TaskVerifying))
	task := &prd.Story[0].Tasks[0]
	texts := func() []string {
		return []string{buildEscalationRetryPrompt(task), buildReviewSummary(task, time.Now()).Text}
	}
	for _, s := range texts() {
		if strings.Count(s, "Attempt 1\n") != 1 || !strings.Contains(s, "daemon_restart") {
			t.Fatalf("before the end: %s", s)
		}
	}
	m.recordFailedAttempt(context.Background(), prd, task, attemptRun{SessionID: "sess-gone", Adopted: true, AttemptsBefore: 1},
		attemptFailure{Outcome: "failed", EndReason: "verifier_failed", Check: "verifier"})
	for _, s := range texts() {
		if strings.Count(s, "Session: sess-gone") != 1 || strings.Contains(s, "daemon_restart") {
			t.Fatalf("after the end: %s", s)
		}
	}
}

func TestAttemptRecordTheFinalEndsOwnFactsWin(t *testing.T) {
	old, exit := stopRecord(), 1
	got := finishInterrupted(old, TaskAttempt{TmuxSession: "new", QueueWaitSeconds: 8, VerifySeconds: 9,
		SnapshotRef: "refs/new", RunnerExitStatus: &exit, RunnerProcesses: []string{"new"},
		MemoryKilled: true, PeakMemoryMB: 2, CeilingMB: 1, KilledProcess: "ld"})
	if got.TmuxSession != "new" || got.QueueWaitSeconds != 8 || got.VerifySeconds != 9 {
		t.Errorf("timing or terminal = %+v", got)
	}
	if got.SnapshotRef != "refs/new" || got.ChangedFiles != nil {
		t.Errorf("snapshot = %q %v", got.SnapshotRef, got.ChangedFiles)
	}
	if *got.RunnerExitStatus != 1 || got.RunnerLastOutput != nil || got.RunnerProcesses[0] != "new" {
		t.Errorf("runner evidence = %+v", got)
	}
	if got.PeakMemoryMB != 2 || got.CeilingMB != 1 || got.KilledProcess != "ld" {
		t.Errorf("memory evidence = %+v", got)
	}
	got = finishInterrupted(old, TaskAttempt{RunnerLastOutput: []string{"new"}})
	if got.RunnerLastOutput[0] != "new" || got.RunnerProcesses != nil {
		t.Errorf("runner output alone = %v %v", got.RunnerLastOutput, got.RunnerProcesses)
	}
}

func TestAttemptRecordOnlyThisLaunchsStopRecordIsRewritten(t *testing.T) {
	for name, edit := range map[string]func(*TaskAttempt){
		"another session":          func(a *TaskAttempt) { a.SessionID = "sess-other" },
		"not a stop of the daemon": func(a *TaskAttempt) { a.EndReason = "stalled" },
	} {
		m := restartManager(t)
		lt := interruptedTask(TaskVerifying)
		edit(&lt.Attempts[0])
		prd := storedTask(t, m, lt)
		task := &prd.Story[0].Tasks[0]
		m.recordFailedAttempt(context.Background(), prd, task, attemptRun{SessionID: "sess-gone", Adopted: true},
			attemptFailure{Outcome: "failed", EndReason: "check_refused"})
		if len(task.Attempts) != 2 || task.Attempts[1].Number != 2 {
			t.Errorf("%s: records = %+v", name, task.Attempts)
		}
	}
}

func TestAttemptRecordNothingIsWrittenWithoutAnOpenLaunch(t *testing.T) {
	for name, edit := range map[string]func(*Task){
		"no session":        func(tk *Task) { tk.SessionID = "" },
		"never started":     func(tk *Task) { tk.StartedAt = nil },
		"a child Automaton": func(tk *Task) { tk.SpawnPRD = true },
	} {
		m := restartManager(t)
		lt := launchedTask(TaskInProgress)
		edit(&lt)
		prd := storedTask(t, m, lt)
		m.recordLostLaunch(&prd.Story[0].Tasks[0])
		if got := prd.Story[0].Tasks[0].Attempts; len(got) != 0 {
			t.Errorf("%s: records = %+v", name, got)
		}
	}
	m := restartManager(t)
	prd := storedTask(t, m, launchedTask(TaskCompleted))
	task := &prd.Story[0].Tasks[0]
	m.recordInterruptedAttempt(prd, task, attemptRun{SessionID: "sess-gone"})
	if len(task.Attempts) != 0 {
		t.Errorf("a completed task was recorded as interrupted: %+v", task.Attempts)
	}
}
