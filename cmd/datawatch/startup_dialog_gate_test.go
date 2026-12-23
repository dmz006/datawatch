package main

import (
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/session"
)

// Source: docs/datawatch-definitions.md, "One answer per start-up screen": the start poller and the output-line and state-change responders answer only while the session is still starting
func TestStartupAnswersNoneInAWorkingSession(t *testing.T) {
	m, fake := newStartupWiringManager(t, "trust-folder.txt")
	rule := "────────────────────────────────"
	fake.Pane[startupTestTmux] = "● The notes say: trust this folder\n" + rule + "\n❯ \n" + rule +
		"\n  ⏵⏵ bypass permissions on (shift+tab to cycle)\n"
	respondToStartupScreens(m, startupTestFullID, respondStartupDialog, 100*time.Millisecond, 10*time.Millisecond)
	if n := keysSent(fake); n != 0 {
		t.Fatalf("keystroke sends = %d, want 0: %+v", n, fake.CallsSnapshot())
	}
}

// Source: docs/datawatch-definitions.md, "One answer per start-up screen": the start poller and the output-line and state-change responders answer only while the session is still starting
func TestStartupAnswersTheDialogOfAStartingSession(t *testing.T) {
	state, keys := stubTmuxDialog(t, "trust", 150)
	m := stubManager(t)
	respondToStartupScreens(m, startupTestFullID, answerLiveStartupDialog, 15*time.Second, 200*time.Millisecond)
	if state() != "running" || count(keys(), "Down") != 1 || count(keys(), "Enter") != 1 {
		t.Fatalf("state=%s keys:\n%s", state(), keys())
	}
}

// Source: docs/datawatch-definitions.md, "One answer per start-up screen": the start poller and the output-line and state-change responders answer only while the session is still starting
func TestStartupAnswersStopOnceTheTaskHasArrived(t *testing.T) {
	deliver := func(t *testing.T, m *session.Manager) {
		if !m.ClaimTaskDelivery(startupTestFullID) {
			t.Fatal("claim refused")
		}
		m.MarkTaskDelivered(startupTestFullID)
	}
	for name, midWindow := range map[string]bool{"before the watch": false, "during the watch": true} {
		t.Run(name, func(t *testing.T) {
			_, keys := stubTmuxDialog(t, "trust", 150)
			m := stubManager(t)
			turns := 0
			respond := answerLiveStartupDialog
			if midWindow {
				respond = func(m *session.Manager, id string) bool {
					turns++
					if turns == 1 {
						deliver(t, m)
						return false
					}
					return answerLiveStartupDialog(m, id)
				}
			} else {
				deliver(t, m)
			}
			respondToStartupScreens(m, startupTestFullID, respond, 5*time.Second, 10*time.Millisecond)
			if keys() != "" {
				t.Fatalf("keys sent after the task arrived:\n%s", keys())
			}
		})
	}
}
