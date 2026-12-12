package main

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/sessionfacts"
)

// Keystroke table rule (internal/session/keystroke_call_sites_test.go): a sender no person asked for passes an automated source.
func TestDaemonSendRefusesANonAutomatedSource(t *testing.T) {
	mgr, fake := adapterManager(t)
	a := &daemonSessions{mgr: mgr, cfg: config.DefaultConfig()}
	live := adapterRecord(t, mgr, "cc01", "", session.Session{TmuxSession: "cs-cc01", BackendFamily: "claude-code", State: session.StateRunning})
	empty, err := os.ReadFile("../../internal/session/testdata/unsent/claude-nocolor-empty.ansi")
	if err != nil {
		t.Fatal(err)
	}
	fake.Pane[live.TmuxSession] = string(empty)
	typed := func(text string) bool {
		for _, c := range fake.CallsSnapshot() {
			if c.Session == live.TmuxSession && strings.Contains(strings.Join(c.Args, " "), text) {
				return true
			}
		}
		return false
	}
	h := sessionfacts.Handle{ID: live.FullID}

	for _, source := range []string{"", "web"} {
		for _, hold := range []bool{false, true} {
			err := a.Send(context.Background(), h, sessionfacts.Input{Text: "not for typing", Source: source, HoldWhileBusy: hold})
			if err == nil {
				t.Errorf("source %q hold=%v: no error", source, hold)
			}
		}
	}
	if typed("not for typing") {
		t.Error("a refused input was typed into the session")
	}

	if err := a.Send(context.Background(), h, sessionfacts.Input{Text: "carry on", Source: "automaton"}); err != nil {
		t.Fatal(err)
	}
	if !typed("carry on") {
		t.Error("input from an automated source was not typed")
	}
}
