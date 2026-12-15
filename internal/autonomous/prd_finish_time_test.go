package autonomous

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous/scan"
)

// Source: docs/datawatch-definitions.md, "Finish time" (a finished Automaton carries one finish time; blocked always carries a reason).
var finishedStatuses = []PRDStatus{PRDCompleted, PRDFailed, PRDCancelled, PRDRejected, PRDArchived}

func newFinishTimeStore(t *testing.T) *Store {
	t.Helper()
	st, err := NewStore(filepath.Join(t.TempDir(), "prds.json"))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestEveryMoveToAFinishedStatusStoresAFinishTime(t *testing.T) {
	for _, status := range finishedStatuses {
		t.Run("SavePRD/"+string(status), func(t *testing.T) {
			st := newFinishTimeStore(t)
			if err := st.SavePRD(&PRD{ID: "p1", Status: PRDRunning}); err != nil {
				t.Fatal(err)
			}
			if err := st.SavePRD(&PRD{ID: "p1", Status: status}); err != nil {
				t.Fatal(err)
			}
			got, _ := st.GetPRD("p1")
			if got.FinishedAt == nil || got.FinishedAt.IsZero() {
				t.Fatalf("status %s saved with no finish time", status)
			}
		})
		t.Run("CommitPRDIfRev/"+string(status), func(t *testing.T) {
			st := newFinishTimeStore(t)
			if err := st.SavePRD(&PRD{ID: "p1", Status: PRDRunning}); err != nil {
				t.Fatal(err)
			}
			rev, _ := st.PRDRev("p1")
			err := st.CommitPRDIfRev("p1", rev, func(p *PRD) bool {
				p.Status = status
				return true
			})
			if err != nil {
				t.Fatal(err)
			}
			got, _ := st.GetPRD("p1")
			if got.FinishedAt == nil || got.FinishedAt.IsZero() {
				t.Fatalf("status %s committed with no finish time", status)
			}
		})
	}
}

func TestFinishTimeIsKeptByLaterSavesAndClearedOnReopen(t *testing.T) {
	st := newFinishTimeStore(t)
	p := &PRD{ID: "p1", Status: PRDCompleted}
	if err := st.SavePRD(p); err != nil {
		t.Fatal(err)
	}
	first := *p.FinishedAt
	p.Status = PRDArchived
	if err := st.SavePRD(p); err != nil {
		t.Fatal(err)
	}
	if !p.FinishedAt.Equal(first) {
		t.Errorf("finish time moved from %v to %v on a later save", first, *p.FinishedAt)
	}
	p.Status = PRDRunning
	if err := st.SavePRD(p); err != nil {
		t.Fatal(err)
	}
	if p.FinishedAt != nil {
		t.Errorf("finish time %v kept on a reopened Automaton", *p.FinishedAt)
	}
}

func TestBlockedWithoutAReasonIsRefused(t *testing.T) {
	t.Run("SavePRD", func(t *testing.T) {
		st := newFinishTimeStore(t)
		if err := st.SavePRD(&PRD{ID: "p1", Status: PRDRunning}); err != nil {
			t.Fatal(err)
		}
		err := st.SavePRD(&PRD{ID: "p1", Status: PRDBlocked})
		if err == nil || !strings.Contains(err.Error(), "p1") {
			t.Fatalf("blocked with no reason: err = %v, want an error naming p1", err)
		}
		got, _ := st.GetPRD("p1")
		if got.Status != PRDRunning {
			t.Errorf("status = %s after a refused save, want running", got.Status)
		}
	})
	t.Run("CommitPRDIfRev", func(t *testing.T) {
		st := newFinishTimeStore(t)
		if err := st.SavePRD(&PRD{ID: "p1", Status: PRDRunning}); err != nil {
			t.Fatal(err)
		}
		rev, _ := st.PRDRev("p1")
		err := st.CommitPRDIfRev("p1", rev, func(p *PRD) bool {
			p.Status = PRDBlocked
			return true
		})
		if err == nil || !strings.Contains(err.Error(), "p1") {
			t.Fatalf("blocked with no reason: err = %v, want an error naming p1", err)
		}
		got, _ := st.GetPRD("p1")
		if got.Status != PRDRunning {
			t.Errorf("status = %s after a refused commit, want running", got.Status)
		}
	})
	t.Run("a reason is accepted", func(t *testing.T) {
		st := newFinishTimeStore(t)
		if err := st.SavePRD(&PRD{ID: "p1", Status: PRDBlocked, BlockedReason: "guardrail blocked"}); err != nil {
			t.Fatal(err)
		}
	})
}

// Fixtures that park an Automaton at blocked give it the reason the store now requires.
func blockedFixtureReason(p *PRD) {
	if p.Status == PRDBlocked && strings.TrimSpace(p.BlockedReason) == "" {
		p.BlockedReason = "fixture: blocked for the test"
	}
}

// Source: docs/datawatch-definitions.md, "Finish time" (an old blocked record keeps saving; a move into blocked still needs a reason).
func TestOldBlockedRecordKeepsSavingAfterARestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "prds.json")
	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SavePRD(&PRD{ID: "p1", Status: PRDBlocked, BlockedReason: "judge said block"}); err != nil {
		t.Fatal(err)
	}
	// An old record: blocked with no reason, written before the refusal existed.
	st.MutatePRD("p1", func(p *PRD) bool { p.BlockedReason = ""; return true })
	reopened, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := reopened.GetPRD("p1")
	if err := reopened.SavePRD(got); err != nil {
		t.Fatalf("saving an old blocked record with no reason: %v", err)
	}
	got.Status = PRDRunning
	if err := reopened.SavePRD(got); err != nil {
		t.Fatal(err)
	}
	got.Status = PRDBlocked
	if err := reopened.SavePRD(got); err == nil {
		t.Error("a move into blocked with no reason was saved")
	}
}

// Source: docs/datawatch-definitions.md, "Finish time" (a finish time is stamped on a move to a finished status, not on an old finished record).
func TestOldFinishedRecordWithoutFinishTimeGetsNoNewOne(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "prds.json")
	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SavePRD(&PRD{ID: "p1", Status: PRDCompleted}); err != nil {
		t.Fatal(err)
	}
	// An old record: finished with no finish time.
	st.MutatePRD("p1", func(p *PRD) bool { p.FinishedAt = nil; return true })
	reopened, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := reopened.GetPRD("p1")
	if err := reopened.SavePRD(got); err != nil {
		t.Fatal(err)
	}
	if got.FinishedAt != nil {
		t.Errorf("an old finished record got a finish time %v on a save that did not move it", *got.FinishedAt)
	}
	got.Status = PRDRunning
	if err := reopened.SavePRD(got); err != nil {
		t.Fatal(err)
	}
	got.Status = PRDFailed
	if err := reopened.SavePRD(got); err != nil {
		t.Fatal(err)
	}
	if got.FinishedAt == nil {
		t.Error("a move from running to failed stored no finish time")
	}
}

// Source: docs/datawatch-definitions.md, "Held Automaton (operator hold)" (a release restores the blocked status; an old record with no reason is released with the stated reason).
func TestReleaseHoldOnOldBlockedRecordWithNoReason(t *testing.T) {
	for name, prior := range map[string]string{"empty": "", "blank": "  "} {
		t.Run(name, func(t *testing.T) {
			m, _ := newHoldManager(t)
			p := newOperatorHoldPRD(t, m, PRDBlocked, "judge said block")
			if _, err := m.Hold(p.ID, HoldRequest{Reason: "waiting for the release"}, "operator"); err != nil {
				t.Fatalf("Hold: %v", err)
			}
			// An old record: the hold was taken on a blocked record with no reason.
			m.Store().MutatePRD(p.ID, func(q *PRD) bool { q.Hold.PriorBlockedReason = prior; return true })
			released, err := m.ReleaseHold(p.ID, "operator", "")
			if err != nil {
				t.Fatalf("ReleaseHold on an old hold with no reason: %v", err)
			}
			if released.Status != PRDBlocked || released.Hold != nil {
				t.Errorf("after release: status=%q hold=%v", released.Status, released.Hold)
			}
			if want := "blocked: no reason was recorded by ReleaseHold"; released.BlockedReason != want {
				t.Errorf("BlockedReason = %q, want %q", released.BlockedReason, want)
			}
		})
	}
}

// Source: docs/datawatch-definitions.md, "Finish time" (a restore that moves a record to a finished status stores a finish time).
func TestRestoredClosedRecordStoresAFinishTime(t *testing.T) {
	m, api := gateFixture(t)
	prd := gatePRD(t, m, testProjectDir(t), time.Minute)
	p, _ := m.Store().GetPRD(prd.ID)
	m.Store().WithLock(func() {
		applyClosedOutcome(p, OutcomeDelivered, "", "", time.Now())
		p.Decisions = append(p.Decisions, Decision{At: time.Now(), Kind: DecisionClosedOutcome, Actor: "someone"})
	})
	if err := m.Store().SavePRD(p); err != nil {
		t.Fatal(err)
	}
	api.resumeRunningPRDs()
	if err := api.WaitIdle(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Store().SnapshotPRD(prd.ID)
	if got.Status != PRDCompleted {
		t.Fatalf("restored status = %q; want %q", got.Status, PRDCompleted)
	}
	if got.FinishedAt == nil {
		t.Error("the restored record has no finish time")
	}
}

// Source: docs/datawatch-definitions.md, "Finish time" (stored on the move to a finished status).
func TestFinishTimeSurvivesAnUnrelatedWriteBeforeTheSave(t *testing.T) {
	st := newFinishTimeStore(t)
	p := &PRD{ID: "p1", Status: PRDRunning, WaitReason: "waiting for a slot"}
	if err := st.SavePRD(p); err != nil {
		t.Fatal(err)
	}
	st.WithLock(func() { p.Status = PRDCancelled })
	st.MutatePRD("p1", func(q *PRD) bool { q.WaitReason = ""; return true })
	if err := st.SavePRD(p); err != nil {
		t.Fatal(err)
	}
	if p.FinishedAt == nil {
		t.Error("cancelled with no finish time")
	}
}

// Source: docs/datawatch-definitions.md, "Finish time" (kept through later finished saves, cleared on reopen).
func TestReopenThroughCommitThenFailStoresAFinishTime(t *testing.T) {
	st := newFinishTimeStore(t)
	if err := st.SavePRD(&PRD{ID: "p1", Status: PRDCompleted}); err != nil {
		t.Fatal(err)
	}
	rev, _ := st.PRDRev("p1")
	if err := st.CommitPRDIfRev("p1", rev, func(p *PRD) bool { p.Status = PRDRunning; return true }); err != nil {
		t.Fatal(err)
	}
	p, _ := st.GetPRD("p1")
	p.Status = PRDFailed
	if err := st.SavePRD(p); err != nil {
		t.Fatal(err)
	}
	if p.FinishedAt == nil {
		t.Error("failed with no finish time")
	}
}

// Source: docs/datawatch-definitions.md, "Finish time" (cleared on reopen, the next finish stores a new one).
func TestReopenInMutatePRDThenFailStoresAFinishTime(t *testing.T) {
	st := newFinishTimeStore(t)
	if err := st.SavePRD(&PRD{ID: "p1", Status: PRDCompleted}); err != nil {
		t.Fatal(err)
	}
	st.MutatePRD("p1", func(q *PRD) bool { q.Status, q.FinishedAt = PRDRunning, nil; return true })
	p, _ := st.GetPRD("p1")
	p.Status = PRDFailed
	if err := st.SavePRD(p); err != nil {
		t.Fatal(err)
	}
	if p.FinishedAt == nil {
		t.Error("failed with no finish time")
	}
}

// Source: docs/datawatch-definitions.md, "Finish time" (a refused save leaves the record as it was; a blank reason is no reason).
func TestRefusedCommitLeavesStatusReasonAndFinishTime(t *testing.T) {
	st := newFinishTimeStore(t)
	if err := st.SavePRD(&PRD{ID: "p1", Status: PRDCompleted}); err != nil {
		t.Fatal(err)
	}
	saved, _ := st.GetPRD("p1")
	first := *saved.FinishedAt
	rev, _ := st.PRDRev("p1")
	err := st.CommitPRDIfRev("p1", rev, func(p *PRD) bool {
		p.Status, p.BlockedReason, p.FinishedAt = PRDBlocked, "  ", nil
		return true
	})
	if err == nil {
		t.Fatal("a move into blocked with a blank reason was committed")
	}
	got, _ := st.GetPRD("p1")
	if got.Status != PRDCompleted || got.BlockedReason != "" {
		t.Errorf("after a refused commit: status=%s reason=%q", got.Status, got.BlockedReason)
	}
	if got.FinishedAt == nil || !got.FinishedAt.Equal(first) {
		t.Errorf("after a refused commit: finish time %v, want %v", got.FinishedAt, first)
	}
}

// Source: docs/datawatch-definitions.md, "Finish time" (one finish time: a time the record already carries is kept).
func TestMoveToFinishedKeepsAFinishTimeTheRecordCarries(t *testing.T) {
	st := newFinishTimeStore(t)
	p := &PRD{ID: "p1", Status: PRDRunning}
	if err := st.SavePRD(p); err != nil {
		t.Fatal(err)
	}
	earlier := time.Now().Add(-time.Hour)
	p.Status, p.FinishedAt = PRDCompleted, &earlier
	if err := st.SavePRD(p); err != nil {
		t.Fatal(err)
	}
	if !p.FinishedAt.Equal(earlier) {
		t.Errorf("finish time %v, want the carried %v", *p.FinishedAt, earlier)
	}
}

// Source: docs/datawatch-definitions.md, "Finish time" (a blocked Automaton always carries a reason).
func TestRunBlocksWithAReasonWhenATaskHasASetupFault(t *testing.T) {
	setupFault := func(_ context.Context, _ *PRD, _ *Task) (VerificationResult, error) {
		return VerificationResult{OK: false, Category: "setup", Summary: "go: command not found"}, nil
	}
	for _, concurrency := range []int{1, 2} {
		t.Run(fmt.Sprintf("concurrency %d", concurrency), func(t *testing.T) {
			m, _ := NewManager(t.TempDir(), DefaultConfig(), fakeDecompose)
			prd, _ := m.CreatePRD("spec", "/p", "claude", "", EffortNormal)
			_ = m.Store().SetStories(prd.ID, []Story{{Title: "S", Tasks: []Task{{Title: "T", Spec: "do"}}}})
			prd, _ = m.Store().GetPRD(prd.ID)
			prd.Status, prd.MaxConcurrentTasks = PRDApproved, concurrency
			_ = m.Store().SavePRD(prd)

			_ = m.Run(context.Background(), prd.ID, fakeSpawn, setupFault)

			got, _ := m.Store().GetPRD(prd.ID)
			if want := "blocked: no reason was recorded by the task-result loop"; got.Status != PRDBlocked || got.BlockedReason != want {
				t.Errorf("status=%s reason=%q, want blocked with %q", got.Status, got.BlockedReason, want)
			}
		})
	}
}

// Source: docs/datawatch-definitions.md, "Finish time" (a blocked Automaton always carries a reason).
func TestRunBlocksWithAReasonWhenAStoryFails(t *testing.T) {
	fail := func(_ context.Context, _ *PRD, _ *Task) (VerificationResult, error) {
		return VerificationResult{}, fmt.Errorf("simulated failure")
	}
	for _, concurrency := range []int{1, 2} {
		t.Run(fmt.Sprintf("concurrency %d", concurrency), func(t *testing.T) {
			m, _ := NewManager(t.TempDir(), DefaultConfig(), fakeDecompose)
			prd, _ := m.CreatePRD("spec", "/p", "claude", "", EffortNormal)
			_ = m.Store().SetStories(prd.ID, []Story{
				{Title: "S1", Tasks: []Task{{Title: "T1", Spec: "do"}}},
				{Title: "S2", Tasks: []Task{{Title: "T2", Spec: "more"}}},
			})
			prd, _ = m.Store().GetPRD(prd.ID)
			// T2 waits for T1, so work is still left when the story fails.
			prd.Story[1].Tasks[0].DependsOn = []string{prd.Story[0].Tasks[0].ID}
			prd.Status, prd.MaxConcurrentTasks = PRDApproved, concurrency
			_ = m.Store().SavePRD(prd)

			_ = m.Run(context.Background(), prd.ID, fakeSpawn, fail)

			got, _ := m.Store().GetPRD(prd.ID)
			want := `story "S1" failed after all retries; fix or retry its task to continue`
			if got.Status != PRDBlocked || got.BlockedReason != want {
				t.Errorf("status=%s reason=%q, want blocked with %q", got.Status, got.BlockedReason, want)
			}
		})
	}
}

// Source: docs/datawatch-definitions.md, "Finish time" (a blocked Automaton always carries a reason).
func TestRunBlocksWithAReasonWhenAProjectRuleFiresAtTheEnd(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Scan.ProjectRules = []scan.ProjectRule{{ID: "prd-rule", Name: "prd-level check", Type: scan.RuleTypePresence,
		Granularity: scan.GranularityPRD, Severity: scan.SeverityError, Pattern: "nonexistent-prd.md"}}
	m, _ := NewManager(t.TempDir(), cfg, fakeDecompose)
	prd, _ := m.CreatePRD("spec", t.TempDir(), "claude", "", EffortNormal)
	_ = m.Store().SetStories(prd.ID, []Story{{Title: "S", Tasks: []Task{{Title: "T", Spec: "do"}}}})
	prd, _ = m.Store().GetPRD(prd.ID)
	prd.Status = PRDApproved
	_ = m.Store().SavePRD(prd)

	_ = m.Run(context.Background(), prd.ID, fakeSpawn, fakeVerify)

	got, _ := m.Store().GetPRD(prd.ID)
	want := "a project rule for the whole Automaton fired when it finished"
	if got.Status != PRDBlocked || got.BlockedReason != want {
		t.Errorf("status=%s reason=%q, want blocked with %q", got.Status, got.BlockedReason, want)
	}
}

// Source: docs/datawatch-definitions.md, "Finish time" (a blocked Automaton always carries a reason).
func TestRollupToBlockedWithNoReasonNamesItsWriter(t *testing.T) {
	m, _ := NewManager(t.TempDir(), DefaultConfig(), fakeDecompose)
	prd, _ := m.CreatePRD("spec", "/p", "claude", "", EffortNormal)
	rev, _ := m.Store().PRDRev(prd.ID)

	if _, ok := m.commitRollupStatus(prd, prd.Status, rev, PRDBlocked, "some_rule", ""); !ok {
		t.Fatal("the rollup to blocked was not committed")
	}

	got, _ := m.Store().GetPRD(prd.ID)
	if want := "blocked: no reason was recorded by commitRollupStatus (some_rule)"; got.BlockedReason != want {
		t.Errorf("BlockedReason = %q, want %q", got.BlockedReason, want)
	}
}
