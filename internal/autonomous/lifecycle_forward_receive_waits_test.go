// Tests for the wait statuses that datawatch itself emits but the receiving
// side's known-kind list used to refuse: prd.held, task.review_needed and
// task.waiting_decision (lifecycle_forward_receive.go). The envelope is
// built the same way as lifecycle_forward_receive_test.go.

package autonomous

import (
	"errors"
	"testing"
	"time"
)

// TestForwardReceiveAcceptsHeldReviewAndDecision: all three waiting statuses
// are accepted, and each refusal (before the fix) is the known-kind refusal,
// not a shape or loop error.
func TestForwardReceiveAcceptsHeldReviewAndDecision(t *testing.T) {
	m := recvManager(recvEnabled(), recvLocal)
	kinds := []struct {
		name      string
		kind      string
		level     LifecycleLevel
		oldStatus string
		newStatus string
	}{
		{"prd.held", PRDStatusKind(PRDHeld), LevelPRD, string(PRDRunning), string(PRDHeld)},
		{"task.review_needed", TaskStatusKind(TaskReviewNeeded), LevelTask, string(TaskInProgress), string(TaskReviewNeeded)},
		{"task.waiting_decision", TaskStatusKind(TaskWaitingDecision), LevelTask, string(TaskInProgress), string(TaskWaitingDecision)},
	}
	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			got := make(chan LifecycleEvent, 1)
			defer m.Subscribe(LifecycleFilter{}, func(ev LifecycleEvent) { got <- ev })()

			ev := recvPRDEvent()
			ev.Kind, ev.Level = k.kind, k.level
			ev.OldStatus, ev.NewStatus = k.oldStatus, k.newStatus
			env := recvEnvelope(ev, originChain())

			err := m.ReceiveForwardedEvent(env)
			if err != nil {
				if errors.Is(err, ErrForwardReceiveInvalid) {
					t.Fatalf("%s refused: %v (want accepted)", k.name, err)
				}
				t.Fatalf("%s: unexpected error %v (want accepted)", k.name, err)
			}
			select {
			case out := <-got:
				if out.Kind != k.kind || out.NewStatus != k.newStatus {
					t.Errorf("delivered event = %+v, want kind %s new status %s", out, k.kind, k.newStatus)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("accepted event %s was not re-emitted to local subscribers", k.name)
			}
		})
	}
}
