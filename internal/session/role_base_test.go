package session

import (
	"testing"
	"time"
)

func withRoleBases(t *testing.T, bases map[string]string) {
	t.Helper()
	SetRoleBaseResolver(func(name string) string {
		if b, ok := bases[name]; ok {
			return b
		}
		return name
	})
	t.Cleanup(func() { SetRoleBaseResolver(nil) })
}

// Decision 2026-12-03: a role added by the operator behaves like its base role.
func TestCustomRoleBasedOnSupervisorGetsTheSupervisorClass(t *testing.T) {
	withRoleBases(t, map[string]string{"night-watch": "supervisor", "reviewer": "verifier"})
	if got := AdmitClassForLaunchRole("night-watch"); got != "supervisor" {
		t.Errorf("class of a supervisor-based role = %q, want supervisor", got)
	}
	if got := AdmitClassForLaunchRole("reviewer"); got != "" {
		t.Errorf("class of a verifier-based role = %q, want empty", got)
	}
}

// Decision 2026-12-03: a role added by the operator behaves like its base role.
func TestCustomRoleBasedOnSupervisorOneShotPassEnds(t *testing.T) {
	withRoleBases(t, map[string]string{"night-watch": "supervisor"})
	mgr, sess := startSupervisorPass(t)
	cur, _ := mgr.GetSession(sess.FullID)
	cur.LaunchRole = "night-watch"
	if err := mgr.SaveSession(cur); err != nil {
		t.Fatal(err)
	}
	mgr.NoteHookBoardEvent(sess.FullID, "Stop")
	setStopAge(mgr, sess.FullID, time.Minute)
	got := mgr.FinishedOneShots()
	if len(got) != 1 || got[0].FullID != sess.FullID {
		t.Fatalf("FinishedOneShots = %+v, want the custom-role pass %s", got, sess.FullID)
	}
}

// Decision 2026-12-03: a role added by the operator behaves like its base role.
func TestCustomRoleBasedOnSupervisorIsNotClosedAsFinishedIdle(t *testing.T) {
	withRoleBases(t, map[string]string{"night-watch": "supervisor"})
	r := newIdleRig(t)
	r.sess.LaunchRole = "night-watch"
	if err := r.mgr.store.Save(r.sess); err != nil {
		t.Fatal(err)
	}
	r.wantLeft(r.run(40 * time.Minute))
}

// Decision 2026-12-03: a role added by the operator behaves like its base role.
func TestBuiltInWordsBehaveAsBefore(t *testing.T) {
	for _, set := range []bool{false, true} {
		if set {
			withRoleBases(t, map[string]string{"night-watch": "supervisor"})
		}
		for role, want := range map[string]string{"supervisor": "supervisor", "worker": "", "verifier": "", "planner": "", "judge": "", "": "", "unknown": ""} {
			if got := AdmitClassForLaunchRole(role); got != want {
				t.Errorf("resolver set=%v: class of %q = %q, want %q", set, role, got, want)
			}
		}
	}
}
