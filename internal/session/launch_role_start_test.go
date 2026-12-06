package session

import (
	"testing"
	"time"
)

func startRoleSubprocess(t *testing.T, f placementHookFixture, opts *StartOptions) *Session {
	t.Helper()
	opts.Subprocess = true
	sess, err := f.mgr.Start(t.Context(), "role at start", "", f.projectDir, opts)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		f.mgr.WaitBackground()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if cur, ok := f.mgr.store.Get(sess.FullID); ok && cur.State.IsTerminal() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	return sess
}

// Decision 2026-12-03: the role is set at session start.
func TestRoleIsOnTheSessionRecordTheMomentItStarts(t *testing.T) {
	f := newPlacementHookManager(t)
	sess := startRoleSubprocess(t, f, &StartOptions{LaunchRole: " verifier "})

	got, ok := f.mgr.store.Get(sess.FullID)
	if !ok {
		t.Fatalf("session %s is not in the store right after Start", sess.FullID)
	}
	if got.LaunchRole != "verifier" {
		t.Fatalf("stored LaunchRole = %q right after Start, want %q", got.LaunchRole, "verifier")
	}
}

// Decision 2026-12-03: the role is set at session start.
func TestPlainStartHasNoRole(t *testing.T) {
	f := newPlacementHookManager(t)
	sess := startRoleSubprocess(t, f, &StartOptions{})

	got, ok := f.mgr.store.Get(sess.FullID)
	if !ok {
		t.Fatalf("session %s is not in the store right after Start", sess.FullID)
	}
	if got.LaunchRole != "" {
		t.Fatalf("stored LaunchRole = %q for a start with no role, want empty", got.LaunchRole)
	}
}
