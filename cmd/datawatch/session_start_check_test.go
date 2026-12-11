package main

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/session"
)

// Design piece 66: the daemon judges an adopted worker's start from its screen, the engine gets the verdict.
func TestStartCheckJudgesTheScreen(t *testing.T) {
	var rows []string
	for i := 1; i <= 25; i++ {
		rows = append(rows, fmt.Sprintf("pane row %02d", i))
	}
	silent := strings.Join(rows, "\n")
	base := time.Date(2026, 10, 25, 8, 0, 0, 0, time.UTC)
	const waiting = string(session.StateWaitingInput)

	build := func(t *testing.T, lastLife time.Time) (autonomouspkg.StartCheck, *session.FakeTmux) {
		mgr, fake := adapterManager(t)
		adapterRecord(t, mgr, "sc01", "", session.Session{
			State: session.StateWaitingInput, BackendFamily: "claude-code", TmuxSession: "cs-sc01"})
		a := &daemonSessions{mgr: mgr, cfg: config.DefaultConfig()}
		// A task records its worker by the short id.
		return a.startCheck("sc01", time.Minute, base, lastLife), fake
	}
	captures := func(fake *session.FakeTmux) int {
		n := 0
		for _, c := range fake.Calls {
			if c.Op == "capture-visible" {
				n++
			}
		}
		return n
	}
	observe := func(t *testing.T, c autonomouspkg.StartCheck, after time.Duration, state string) (stalled, judged bool) {
		t.Helper()
		obs, judged := c.Observe(base.Add(after), state)
		stalled, _ = obs.Stalled()
		return stalled, judged
	}

	t.Run("never started past the limit", func(t *testing.T) {
		check, fake := build(t, time.Time{})
		fake.Pane = map[string]string{"cs-sc01": silent}
		if stalled, judged := observe(t, check, 30*time.Second, waiting); stalled || !judged {
			t.Fatalf("inside the limit: stalled=%v judged=%v", stalled, judged)
		}
		if tail := check.FailureTail(); tail != nil {
			t.Fatalf("failure lines before the bound fired: %v", tail)
		}
		if stalled, judged := observe(t, check, 2*time.Minute, waiting); !stalled || !judged {
			t.Fatalf("past the limit: stalled=%v judged=%v", stalled, judged)
		}
		if tail := check.FailureTail(); !reflect.DeepEqual(tail, rows[5:]) {
			t.Fatalf("failure lines = %v, want the last 20 screen rows", tail)
		}
	})

	t.Run("silence is measured from the last evidence of life", func(t *testing.T) {
		check, fake := build(t, base.Add(5*time.Minute))
		fake.Pane = map[string]string{"cs-sc01": silent}
		if stalled, _ := observe(t, check, 5*time.Minute+30*time.Second, waiting); stalled {
			t.Fatal("stalled 30s after the last evidence of life")
		}
		if stalled, _ := observe(t, check, 7*time.Minute, waiting); !stalled {
			t.Fatal("not stalled two minutes after the last evidence of life")
		}
	})

	t.Run("an empty or failed capture is no evidence", func(t *testing.T) {
		check, fake := build(t, time.Time{})
		fake.Pane = map[string]string{"cs-sc01": ""}
		if stalled, judged := observe(t, check, 2*time.Minute, waiting); stalled || judged {
			t.Fatalf("empty capture: stalled=%v judged=%v", stalled, judged)
		}
		fake.Pane["cs-sc01"] = silent
		fake.FailNext = []error{errors.New("capture failed")}
		if stalled, judged := observe(t, check, 3*time.Minute, waiting); stalled || judged {
			t.Fatalf("failed capture: stalled=%v judged=%v", stalled, judged)
		}
		// Neither tick restarted the window, so the next good screen is judged from launch.
		if stalled, judged := observe(t, check, 4*time.Minute, waiting); !stalled || !judged {
			t.Fatalf("screen after blank ticks: stalled=%v judged=%v", stalled, judged)
		}
	})

	t.Run("a session that is not waiting is never read", func(t *testing.T) {
		check, fake := build(t, time.Time{})
		fake.Pane = map[string]string{"cs-sc01": silent}
		for _, state := range []string{string(session.StateRunning), ""} {
			if stalled, judged := observe(t, check, 2*time.Minute, state); stalled || !judged {
				t.Fatalf("state %q: stalled=%v judged=%v", state, stalled, judged)
			}
		}
		if n := captures(fake); n != 0 {
			t.Fatalf("the screen was read %d times", n)
		}
		// Leaving the wait restarts the window, so a screen seen just after is inside it.
		if stalled, _ := observe(t, check, 150*time.Second, waiting); stalled {
			t.Fatal("stalled 30s after the session left running")
		}
		if n := captures(fake); n != 1 {
			t.Fatalf("a waiting session was read %d times, want 1", n)
		}
	})
}
