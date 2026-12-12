package server

import (
	"testing"

	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/workerprofile"
)

// Source: role list design: a role of your own behaves like its base role, profile default included.
// Stand-in role resolver; the stored list's wiring is covered by cmd/datawatch/roles_wiring_test.go.
func TestCustomRoleGetsTheProfileDefaultOfItsBase(t *testing.T) {
	session.SetRoleBaseResolver(func(name string) string {
		switch name {
		case "lead":
			return "supervisor"
		case "architect":
			return "planner"
		}
		return name
	})
	t.Cleanup(func() { session.SetRoleBaseResolver(func(name string) string { return name }) })
	for role, want := range map[string]string{
		"lead": workerprofile.KindSupervisor, "architect": workerprofile.KindPlanner, "builder": "",
	} {
		if got := sessionKindForLaunch(role, "", false); got != want {
			t.Errorf("%s: kind = %q, want %q", role, got, want)
		}
	}
}
