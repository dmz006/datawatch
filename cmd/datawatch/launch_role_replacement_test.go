package main

import (
	"testing"

	"github.com/dmz006/datawatch/internal/session"
)

// Decision 2026-12-05 (role list, answer Q10): a replacement session keeps the role.
func TestFallbackSessionKeepsTheLaunchRole(t *testing.T) {
	got := runFallback(t, "", "claude-code", nil, session.Session{
		LaunchRole: "night-reviewer", SpendRole: "worker", ModelUse: "task",
	})
	if len(got.started) != 1 {
		t.Fatalf("fallback started %d session(s), want 1 (alerts %q)", len(got.started), got.alerts)
	}
	if role := got.started[0].LaunchRole; role != "night-reviewer" {
		t.Fatalf("replacement LaunchRole = %q, want %q", role, "night-reviewer")
	}
}

// Decision 2026-12-05 (role list, answer Q10): a replacement session keeps the role.
func TestExitHookRestartKeepsTheLaunchRole(t *testing.T) {
	orig := &session.Session{Name: "n", Task: "t", LaunchRole: "night-reviewer", SpendRole: "worker"}
	opts := exitHookRestartOptions(orig)
	if opts.LaunchRole != "night-reviewer" {
		t.Fatalf("restart LaunchRole = %q, want %q", opts.LaunchRole, "night-reviewer")
	}
	if opts.SpendRole != "worker" || opts.AdmitClass != "worker" || !opts.AdmitRestart {
		t.Fatalf("restart lost its spend role or admission: %+v", opts)
	}
}
