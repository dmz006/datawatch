package autonomous

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests only mean something under -race: each runs one real operation
// while another goroutine writes the same stored record under the store lock,
// which is how the executor, a plan review and an operator verb meet.

// raceAgainst runs op rounds times while write keeps changing the record.
func raceAgainst(rounds int, write, op func(i int)) {
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				write(i)
			}
		}
	}()
	for i := 0; i < rounds; i++ {
		op(i)
	}
	close(stop)
	wg.Wait()
}

func raceFixture(t *testing.T, status PRDStatus) (*Manager, *PRD) {
	t.Helper()
	m, _ := pairPlanFixture(t)
	prd := newPRDWithTasks(t, m, 1)
	m.store.WithLock(func() { prd.Status = status })
	return m, prd
}

func TestOperatorVerbsReadRecordUnderLock(t *testing.T) {
	flip := func(m *Manager, id string) func(int) {
		return func(i int) {
			m.store.MutatePRD(id, func(p *PRD) bool {
				p.Status = []PRDStatus{PRDCompleted, PRDFailed}[i%2]
				return true
			})
		}
	}
	t.Run("pause", func(t *testing.T) {
		m, prd := raceFixture(t, PRDCompleted)
		raceAgainst(100, flip(m, prd.ID), func(int) {
			if _, err := m.Pause(prd.ID, "test"); err == nil {
				t.Error("Pause accepted a finished Automaton")
			}
		})
	})
	t.Run("resume", func(t *testing.T) {
		m, prd := raceFixture(t, PRDCompleted)
		raceAgainst(100, flip(m, prd.ID), func(int) {
			if _, err := m.Resume(prd.ID, "test"); err == nil {
				t.Error("Resume accepted a finished Automaton")
			}
		})
	})
	t.Run("run", func(t *testing.T) {
		m, prd := raceFixture(t, PRDCompleted)
		raceAgainst(100, flip(m, prd.ID), func(int) {
			if err := m.Run(context.Background(), prd.ID, nil, nil); err == nil {
				t.Error("Run accepted a finished Automaton")
			}
		})
	})
	t.Run("approve", func(t *testing.T) {
		m, prd := raceFixture(t, PRDNeedsReview)
		pending := func(int) {
			m.store.MutatePRD(prd.ID, func(p *PRD) bool {
				p.PlanReview = &PlanReviewVerdict{Pending: true, Mode: PlanReviewModeBlock, Summary: planReviewPendingSummary}
				// A running status passes the closed-work check, so Approve
				// goes on to its own reads of the record.
				p.Status = PRDRunning
				return true
			})
		}
		pending(0)
		raceAgainst(100, pending, func(int) {
			if _, err := m.Approve(prd.ID, "test", ""); err == nil || !strings.Contains(err.Error(), `status "running" is not approvable`) {
				t.Errorf("Approve of a running Automaton: err = %v, want the not-approvable refusal", err)
			}
		})
	})
}

// The rules/context record is attached to the stored Automaton and then
// filled in, while a status read copies the whole record.
func TestRulesContextRecordWritesUnderLock(t *testing.T) {
	m, prd := raceFixture(t, PRDPlanning)
	m.store.WithLock(func() { prd.RulesContext = nil })
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			if _, ok := m.store.SnapshotPRD(prd.ID); !ok {
				t.Error("prd missing")
				return
			}
		}
	}()
	for i := 0; i < 100; i++ {
		if i%2 == 0 {
			m.recordRulesContext(prd)
		}
		m.SetRulesContextDigest(prd, true, i)
	}
	wg.Wait()
}

// A waiting planner polls whether the operator cancelled it, and reads the
// priority it queues with, while operator verbs change the record.
func TestPlannerWaitReadsRecordUnderLock(t *testing.T) {
	t.Run("cancelled", func(t *testing.T) {
		m, prd := raceFixture(t, PRDPlanning)
		raceAgainst(200, func(i int) {
			m.store.WithLock(func() { prd.Status = []PRDStatus{PRDPlanning, PRDDraft}[i%2] })
		}, func(int) {
			if m.plannerCancelled(prd.ID) {
				t.Error("a planning or draft Automaton read as cancelled")
			}
		})
	})
	t.Run("priority", func(t *testing.T) {
		m, prd := raceFixture(t, PRDPlanning)
		raceAgainst(200, func(i int) {
			if err := m.SetPRDPriority(prd.ID, 1+i%2, "operator"); err != nil {
				t.Errorf("SetPRDPriority: %v", err)
			}
		}, func(int) { m.capacityPriorityOf(prd) })
	})
}

// lastDecisionLocked reads the stored record's decisions, which SavePRD
// rewrites under the store lock, so the read must wait for that lock.
func TestLastDecisionLockedReadsUnderStoreLock(t *testing.T) {
	m, prd := raceFixture(t, PRDNeedsReview)
	m.store.WithLock(func() { prd.Decisions = []Decision{{Kind: "approve", Note: "before"}} })
	got := make(chan *Decision, 1)
	m.store.WithLock(func() {
		started := make(chan struct{})
		go func() {
			close(started)
			got <- m.lastDecisionLocked(prd, "approve")
		}()
		<-started
		select {
		case d := <-got:
			t.Error("the decision was read while another goroutine held the store lock")
			got <- d
		case <-time.After(200 * time.Millisecond):
		}
		prd.Decisions = []Decision{{Kind: "approve", Note: "after"}}
	})
	select {
	case d := <-got:
		if d == nil || d.Note != "after" {
			t.Errorf("decision = %+v, want the one written while the lock was held", d)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("lastDecisionLocked did not return after the store lock was released")
	}
}
