package session

import "testing"

// Source: status plan section 4.1 rule R7, a session set-state can no longer write complete.
func TestCompletedRefusedByHandStateOverride(t *testing.T) {
	t.Skip("not built yet: a hand state override can still write complete on a session")
	mgr, _ := newTestManagerWithFake(t)
	sess := newTestSession(t, mgr, "r701")

	err := mgr.OverrideState(sess.FullID, StateComplete, "operator")

	cur, ok := mgr.GetSession(sess.FullID)
	if !ok {
		t.Fatal("fixture: the session is gone")
	}
	if got := mgr.store.Snapshot(cur).State; err == nil || got != StateRunning {
		t.Fatalf("a hand override to %s returned error %v and left the state %s; want an error and %s",
			StateComplete, err, got, StateRunning)
	}
}
