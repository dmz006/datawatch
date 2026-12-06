package pause

import (
	"errors"
	"testing"
)

// Decision 2026-12-03: a role added by the operator behaves like its base role.
func TestCustomRoleNameCannotResumeAPause(t *testing.T) {
	SetRoleNames(func() []string { return []string{"night-watch"} })
	t.Cleanup(func() { SetRoleNames(nil) })
	s, _ := openTemp(t, false)
	_, _ = s.Pause(ScopeGlobal, "", "g", "operator")
	for _, actor := range []string{"night-watch", "night-watch:abc", "night-watch-1"} {
		if _, err := s.Resume(ScopeGlobal, "", actor, ""); !errors.Is(err, ErrNotOperator) {
			t.Fatalf("actor %q resume err = %v, want ErrNotOperator", actor, err)
		}
	}
	if _, err := s.Resume(ScopeGlobal, "", "operator", ""); err != nil {
		t.Fatalf("the operator was refused: %v", err)
	}
}

// Decision 2026-12-03: a role added by the operator behaves like its base role.
func TestBuiltInWordsBehaveAsBefore(t *testing.T) {
	for _, set := range []bool{false, true} {
		if set {
			SetRoleNames(func() []string { return []string{"night-watch"} })
			t.Cleanup(func() { SetRoleNames(nil) })
		}
		for actor, want := range map[string]bool{"operator": true, "alice": true, "supervisor": false, "worker": false, "doer": false, "": false} {
			if got := operatorActor(actor); got != want {
				t.Errorf("list set=%v: operatorActor(%q) = %v, want %v", set, actor, got, want)
			}
		}
	}
}
