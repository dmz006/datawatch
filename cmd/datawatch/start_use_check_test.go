package main

import (
	"testing"

	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/session"
)

// A schedule that comes due before start-up has loaded the model list waits; it
// is not refused for good. With no list after start-up the kind defaults apply.
func TestStartUseCheck_WaitsForTheModelList(t *testing.T) {
	settled := false
	check := startUseCheck(func() *inference.Registry { return nil }, func() bool { return settled })
	if err := check("my-entry", "claude-code", session.UseTaskWork); !session.IsStartWait(err) {
		t.Fatalf("during start-up: %v, want a wait", err)
	}
	settled = true
	if err := check("", "claude-code", session.UseTaskWork); err != nil {
		t.Fatalf("claude-code default: %v", err)
	}
	if err := check("", "opencode", session.UseTaskWork); !inference.IsUseRefused(err) {
		t.Fatalf("opencode default: %v, want a refusal", err)
	}
}
