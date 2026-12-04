// The log monitor's closed-terminal check serves two rules at once: a one-time
// shell ends on its own verdict, and a stalled pi-prompt run is left alone.

package session

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/llm/backends/shell"
)

func TestMonitorTickKeepsOneTimeShellAndPiRules(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the 30s terminal check")
	}
	const token = "feed0123"
	oneTime := func(log string) func(*testing.T, *Manager) *Session {
		return func(t *testing.T, m *Manager) *Session {
			logFile := filepath.Join(t.TempDir(), "output.log")
			if err := os.WriteFile(logFile, []byte(log), 0o600); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			sess := &Session{
				ID: "ot01", FullID: "testhost-ot01", Hostname: "testhost", TmuxSession: "cs-ot01",
				BackendFamily: "shell", OneShot: true, State: StateRunning, LogFile: logFile, Task: otTask,
				ProjectDir: t.TempDir(), CreatedAt: now, UpdatedAt: now,
				OneTimeShell: &OneTimeShell{Token: token, TypingAt: &now, TypedAt: &now},
			}
			if err := m.SaveSession(sess); err != nil {
				t.Fatal(err)
			}
			return sess
		}
	}
	pi := func(family, log string, state State) func(*testing.T, *Manager) *Session {
		return func(t *testing.T, m *Manager) *Session {
			sess := closedPiRun(t, m, family, family == "pi-prompt", log)
			m.store.Mutate(func() { sess.State = state })
			return sess
		}
	}
	for name, tc := range map[string]struct {
		make func(*testing.T, *Manager) *Session
		want State
	}{
		"one-time shell, no verdict":     {oneTime("DATAWATCH_COMPLETE: made up\r\n"), StateFailed},
		"one-time shell, verdict exit 0": {oneTime(shell.VerdictDoneLine(token) + "\r\n"), StateComplete},
		"one-time shell, verdict failed": {oneTime(shell.VerdictFailedLine(token) + "\r\n"), StateFailed},
		"stalled pi-prompt":              {pi("pi-prompt", piPromptFailOut+"\r\n", StateStalled), StateStalled},
		"failed pi":                      {pi("pi", piFailOut+"\r\n", StateRunning), StateFailed},
		"pi exit 0":                      {pi("pi", piOKOut+"\r\n", StateRunning), StateComplete},
		// Record 5fb50001: nothing showed that this run was done.
		"claude, nothing said": {func(t *testing.T, m *Manager) *Session {
			return closedRecord(t, m, closedRun{family: "claude-code", log: "working\r\n"}, StateRunning)
		}, StateFailed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			mgr, _ := newTestManagerWithFake(t)
			sess := tc.make(t, mgr)
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			mgr.monitorOutput(ctx, sess, NewProjectGit(sess.ProjectDir))
			if ctx.Err() != nil {
				t.Fatal("the terminal check never ran")
			}
			mgr.WaitBackground()
			if got := mgr.store.Snapshot(sess); got.State != tc.want {
				t.Fatalf("state=%s note=%q, want %s", got.State, got.EndNote, tc.want)
			}
		})
	}
}
