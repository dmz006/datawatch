// Nothing datawatch or another session sends is typed over text that has not
// been sent. The stand-in terminals under testdata/unsent are real
// `tmux capture-pane -e` screens (see the README there).

package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func uiPane(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "unsent", name+".ansi"))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return string(b)
}

func uiSession(t *testing.T, mgr *Manager, fake *FakeTmux, id, backend, pane string) *Session {
	t.Helper()
	sess := &Session{ID: id, FullID: "testhost-" + id, TmuxSession: "cs-" + id,
		BackendFamily: backend, State: StateWaitingInput, UpdatedAt: time.Now()}
	if err := mgr.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	tdrSetPane(fake, sess.TmuxSession, pane)
	fake.NoEcho = true
	return sess
}

// uiKeys counts every keystroke call the fake received for a session.
func uiKeys(f *FakeTmux, tmuxSession string) int {
	n := 0
	for _, c := range f.CallsSnapshot() {
		if c.Session == tmuxSession && strings.HasPrefix(strings.ToLower(c.Op), "send") {
			n++
		}
	}
	return n
}

// uiNotFree are boxes that hold unsent text, or that datawatch cannot read.
var uiNotFree = []struct{ backend, pane string }{
	{"claude-code", "claude-nocolor-typed"},
	{"claude-code", "claude-nocolor-typed-home"},
	{"claude-code", "claude-nocolor-working-typed"},
	{"claude-code", "claude-nocolor-spaces"},
	{"claude-code", "claude-nocolor-two-rows"},
	{"claude-code", "claude-nocolor-bang-mode"},
	{"claude-code", "claude-nocolor-slash-hint"},
	{"claude-code", "claude-colour-slash-hint"},
	{"claude-code", "claude-colour-typed"},
	{"pi", "pi-typed"},
	{"pi", "pi-typed-home"},
	{"pi", "pi-working-typed"},
	{"pi", "pi-bang-mode"},
	{"pi", "pi-slash-typed"},
	{"pi", "pi-spaces"},
	// pi-prompt is headless: even a screen that looks like an empty box is
	// not one.
	{"pi-prompt", "pi-empty"},
	// Agents datawatch has no proof for: it cannot tell, whatever they show.
	{"shell", "pi-empty"},
	{"opencode", "claude-nocolor-empty"},
	{"goose", "claude-nocolor-empty"},
	{"aider", "pi-empty"},
	{"gemini", "pi-empty"},
	{"codex", "claude-nocolor-empty"},
}

// uiFree are boxes proven empty: bare, or holding only a suggestion.
var uiFree = []struct{ backend, pane string }{
	{"claude-code", "claude-nocolor-empty"},
	{"claude-code", "claude-nocolor-working-empty"},
	{"claude-code", "claude-nocolor-queued-placeholder"},
	{"claude-code", "claude-colour-queued-placeholder"},
	{"claude-code", "claude-colour-empty"},
	{"pi", "pi-empty"},
	{"pi", "pi-working-empty"},
	{"pi", "pi-queued-empty"},
}

func TestUnsentText_AutomatedAndToolSendsNeverTypeOverIt(t *testing.T) {
	for _, tc := range uiNotFree {
		for _, how := range []string{"schedule", "tool"} {
			t.Run(tc.backend+"/"+tc.pane+"/"+how, func(t *testing.T) {
				mgr, fake := newTestManagerWithFake(t)
				sess := uiSession(t, mgr, fake, "ui01", tc.backend, uiPane(t, tc.pane))
				var err error
				if how == "tool" {
					err = mgr.SendToolInput(sess.FullID, "wake up", "mcp")
				} else {
					err = mgr.SendInput(sess.FullID, "wake up", "schedule")
				}
				if err == nil {
					t.Error("no error: the sender was not told the message was held")
				}
				if n := uiKeys(fake, sess.TmuxSession); n != 0 {
					t.Errorf("%d keystroke calls, want none: %+v", n, fake.CallsSnapshot())
				}
			})
		}
	}
}

func TestUnsentText_AFreeBoxIsTypedInto(t *testing.T) {
	for _, tc := range uiFree {
		t.Run(tc.backend+"/"+tc.pane, func(t *testing.T) {
			mgr, fake := newTestManagerWithFake(t)
			sess := uiSession(t, mgr, fake, "ui02", tc.backend, uiPane(t, tc.pane))
			if err := mgr.SendInput(sess.FullID, "wake up", "schedule"); err != nil {
				t.Fatalf("SendInput: %v", err)
			}
			if n := uiKeys(fake, sess.TmuxSession); n == 0 {
				t.Error("nothing typed into a free box")
			}
		})
	}
}

// A person typing in their own terminal, the web terminal or a message they
// send themselves is never held back.
func TestUnsentText_APersonIsNeverBlocked(t *testing.T) {
	for _, tc := range uiNotFree {
		t.Run(tc.backend+"/"+tc.pane, func(t *testing.T) {
			mgr, fake := newTestManagerWithFake(t)
			sess := uiSession(t, mgr, fake, "ui03", tc.backend, uiPane(t, tc.pane))
			if err := mgr.SendRawKeys(sess.FullID, "x"); err != nil {
				t.Fatalf("SendRawKeys: %v", err)
			}
			if err := mgr.SendInput(sess.FullID, "mine", "web"); err != nil {
				t.Fatalf("SendInput web: %v", err)
			}
			if n := uiKeys(fake, sess.TmuxSession); n < 2 {
				t.Errorf("%d keystroke calls, want the person's two", n)
			}
		})
	}
}

// The daemon's other typing paths follow the same rule.
func TestUnsentText_OtherDaemonTypingPaths(t *testing.T) {
	t.Run("automated raw keys", func(t *testing.T) {
		mgr, fake := newTestManagerWithFake(t)
		sess := uiSession(t, mgr, fake, "ui04", "claude-code", uiPane(t, "claude-nocolor-typed"))
		if err := mgr.SendAutomatedRawKeys(sess.FullID, "abc", "automaton"); err == nil {
			t.Error("no error")
		}
		if n := uiKeys(fake, sess.TmuxSession); n != 0 {
			t.Errorf("%d keystroke calls, want none", n)
		}
	})
	t.Run("MCP server retry", func(t *testing.T) {
		mgr, fake := newTestManagerWithFake(t)
		sess := uiSession(t, mgr, fake, "ui05", "claude-code", uiPane(t, "claude-nocolor-typed"))
		mgr.retryMCPServers(sess, 0)
		if n := uiKeys(fake, sess.TmuxSession); n != 0 {
			t.Errorf("%d keystroke calls, want none", n)
		}
	})
	t.Run("rate limit resume", func(t *testing.T) {
		mgr, fake := newTestManagerWithFake(t)
		sess := uiSession(t, mgr, fake, "ui06", "claude-code", uiPane(t, "claude-nocolor-typed"))
		sess.State = StateRateLimited
		if err := mgr.SaveSession(sess); err != nil {
			t.Fatal(err)
		}
		mgr.ResumeRateLimitedSession(t.Context(), sess.FullID)
		if n := uiKeys(fake, sess.TmuxSession); n != 0 {
			t.Errorf("%d keystroke calls, want none", n)
		}
	})
	t.Run("unsent paste recovery with a person's words beside it", func(t *testing.T) {
		fake := NewFakeTmux()
		pane := strings.Replace(uiPane(t, "claude-nocolor-typed"), "hello unsent words", "[Pasted text #1 +9 lines] and my own words", 1)
		tdrSetPane(fake, "cs-ui07", pane)
		_ = confirmPromptSubmitted(fake, "cs-ui07", func() bool { return true }, time.Second, time.Second)
		if n := uiKeys(fake, "cs-ui07"); n != 0 {
			t.Errorf("%d keystroke calls, want no Enter", n)
		}
	})
	t.Run("task delivery never types over a person and keeps their session", func(t *testing.T) {
		mgr, fake := newTestManagerWithFake(t)
		sess := rpSave(t, mgr, fake, "ui08", StateWaitingInput, uiPane(t, "claude-nocolor-typed"))
		fake.NoEcho = true
		store, err := NewScheduleStore(filepath.Join(t.TempDir(), "schedule.json"))
		if err != nil {
			t.Fatal(err)
		}
		mgr.SetScheduleStore(store) // the daemon always has one
		tdrInstallFakeClock(t, mgr, time.Unix(0, 0).UTC())
		if !mgr.ClaimTaskDelivery(sess.FullID) {
			t.Fatal("ClaimTaskDelivery lost the claim")
		}
		if err := mgr.DeliverOneShotTask(sess.FullID, tdTask, 2, 5*time.Second, time.Second); err == nil {
			t.Error("delivery over a person's text reported success")
		}
		if n := uiKeys(fake, sess.TmuxSession); n != 0 {
			t.Errorf("%d keystroke calls, want none", n)
		}
		if got, ok := mgr.GetSession(sess.FullID); !ok || got.State.IsTerminal() {
			t.Error("the session was ended, which loses what the person typed")
		}
	})
}
