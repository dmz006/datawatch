package main

import (
	"testing"

	"github.com/dmz006/datawatch/internal/pause"
	"github.com/dmz006/datawatch/internal/session"
)

// Source: definitions "Role list": a role based on a built-in one is treated like it, through the daemon's own wiring.
func TestRoleResolverAnswersTheStoredRolesBase(t *testing.T) {
	prev := roleList
	l, err := wireRoles(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Add("lead", "", "supervisor"); err != nil {
		t.Fatal(err)
	}
	wireRoleResolvers()
	t.Cleanup(func() {
		session.SetRoleBaseResolver(nil)
		pause.SetRoleNames(nil)
		roleList = prev
	})
	if got := session.BaseRole("lead"); got != "supervisor" {
		t.Errorf("BaseRole(lead) = %q, want supervisor", got)
	}
}
