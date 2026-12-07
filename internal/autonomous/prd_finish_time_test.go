package autonomous

import (
	"path/filepath"
	"strings"
	"testing"
)

// Source: audit/true-done/plan-v7.md section 1 (one status model): a finished
// Automaton carries one finish time and blocked always carries a reason.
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
