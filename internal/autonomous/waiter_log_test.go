package autonomous

// R02: the boot logs must not say a waiter was attached when no waiter is
// connected. SetVerifierReattachFn is never wired outside tests, so both
// boot passes can reach the live-verifier-reattach branch with no waiter
// connected; the log line there must say no waiter connected, not waiter
// attached. Drives the same verifier-live setup as
// verifier_resume_boot_test.go, without calling SetVerifierReattachFn.

import (
	"bytes"
	"log"
	"strings"
	"testing"
)

func TestWaiterLogDoesNotClaimWaiterAttached(t *testing.T) {
	story := func() []Story {
		return []Story{
			{Title: "story", Tasks: []Task{
				{Title: "task", Status: TaskVerifying,
					SessionID: "worker-dead", VerifierSessionID: "verifier-live",
					AttemptCommitSHAs: []string{"abc123"},
				},
			}},
		}
	}

	// noWaiterBoot runs one boot pass with a live verifier session and no
	// waiter wired, capturing the test log, and returns the captured output.
	noWaiterBoot := func(t *testing.T, boot func(m *Manager, prd *PRD)) string {
		t.Helper()
		var buf bytes.Buffer
		orig := log.Writer()
		log.SetOutput(&buf)
		defer log.SetOutput(orig)

		m, prd := verifyingBootManager(t, story())
		m.SetVerifierResultReader(func(prdID, taskID string) (*VerificationResult, bool) { return nil, false })
		m.SetSessionAliveFn(func(id string) bool { return id == "verifier-live" })
		// No SetVerifierReattachFn: the waiter is not wired.

		boot(m, prd)

		// The task is kept verifying: the live-verifier-reattach branch is
		// the one under test, so its log line is what we captured.
		got, _ := m.Store().GetPRD(prd.ID)
		if got.Story[0].Tasks[0].Status != TaskVerifying {
			t.Fatalf("want task kept TaskVerifying on the live verifier, got %q", got.Story[0].Tasks[0].Status)
		}
		return buf.String()
	}

	assertNoWaiterClaim := func(t *testing.T, out string) {
		t.Helper()
		if strings.Contains(out, "waiter attached") {
			t.Fatalf("no waiter wired, but the log claims one was attached:\n%s", out)
		}
		if !strings.Contains(out, "no waiter connected") {
			t.Fatalf("the live-verifier branch log must say no waiter connected, got:\n%s", out)
		}
	}

	t.Run("reset-resume log does not claim a waiter attached", func(t *testing.T) {
		assertNoWaiterClaim(t, noWaiterBoot(t, func(m *Manager, prd *PRD) {
			m.resetInProgressTasksForResume(prd)
		}))
	})

	t.Run("daemon-start log does not claim a waiter attached", func(t *testing.T) {
		assertNoWaiterClaim(t, noWaiterBoot(t, func(m *Manager, prd *PRD) {
			m.reconcileStuckTasks()
		}))
	})
}
