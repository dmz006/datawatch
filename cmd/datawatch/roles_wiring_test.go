package main

import (
	"errors"
	"path/filepath"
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

// Decision 2026-12-03: a role added by the operator behaves like its base role.
// The daemon's call in main.go is covered only by a later run on a sandbox daemon.
func TestRoleListReachesAdmissionAndPause(t *testing.T) {
	l, err := wireRoles(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Add("night-watch", "", "supervisor"); err != nil {
		t.Fatal(err)
	}
	wireRoleResolvers()
	t.Cleanup(func() { session.SetRoleBaseResolver(nil); pause.SetRoleNames(nil); roleList = nil })

	if got := session.AdmitClassForLaunchRole("night-watch"); got != "supervisor" {
		t.Errorf("class of a supervisor-based role = %q, want supervisor", got)
	}
	ps, err := pause.OpenFailClosed(filepath.Join(t.TempDir(), "pause.json"), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ps.Pause(pause.ScopeGlobal, "", "g", "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := ps.Resume(pause.ScopeGlobal, "", "night-watch", ""); !errors.Is(err, pause.ErrNotOperator) {
		t.Errorf("resume by a custom role name err = %v, want ErrNotOperator", err)
	}
}
