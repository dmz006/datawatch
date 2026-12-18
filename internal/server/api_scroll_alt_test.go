package server

import (
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/router"
	"github.com/dmz006/datawatch/internal/session"
)

func scrollAltFixture(t *testing.T, st session.FakeScreenState) (*Server, *session.FakeTmux, string) {
	t.Helper()
	s := bl90Server(t)
	fake := s.manager.WithFakeTmux()
	sess := &session.Session{
		ID: "ab12", FullID: "testhost-ab12", Hostname: "testhost",
		State: session.StateRunning, TmuxSession: "cs-scroll-alt-ab12",
	}
	if err := s.manager.SaveSession(sess); err != nil {
		t.Fatal(err)
	}
	fake.ScreenState = map[string]session.FakeScreenState{sess.TmuxSession: st}
	return s, fake, sess.FullID
}

func scrollAltRun(t *testing.T, s *Server, text string) string {
	t.Helper()
	return renderedReply(t, s.executeCommand(router.Command{}, text, "test"))
}

func scrollAltKeys(fake *session.FakeTmux) [][]string {
	var out [][]string
	for _, c := range fake.CallsSnapshot() {
		if c.Op == "pane-keys" {
			out = append(out, c.Args)
		}
	}
	return out
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestScrollAltCopyModeOnAFullScreenProgramIsNotEntered(t *testing.T) {
	s, fake, id := scrollAltFixture(t, session.FakeScreenState{AlternateOn: true})
	got := scrollAltRun(t, s, "tmux-copy-mode "+id)
	if fake.Count("copy-mode") != 0 {
		t.Errorf("copy-mode was entered on a full-screen program")
	}
	if !strings.HasPrefix(got, "["+id+"] Full-screen app") {
		t.Errorf("reply = %q, want the full-screen note", got)
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestScrollAltCopyModeOnPlainOutputIsEntered(t *testing.T) {
	s, fake, id := scrollAltFixture(t, session.FakeScreenState{})
	got := scrollAltRun(t, s, "tmux-copy-mode "+id)
	if fake.Count("copy-mode") != 1 {
		t.Errorf("copy-mode calls = %d, want 1", fake.Count("copy-mode"))
	}
	if got != "["+id+"] Copy mode entered" {
		t.Errorf("reply = %q", got)
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestScrollAltPageKeysGoToAFullScreenProgram(t *testing.T) {
	for cmd, want := range map[string]string{"tmux-page-up": "PPage", "tmux-page-down": "NPage"} {
		s, fake, id := scrollAltFixture(t, session.FakeScreenState{AlternateOn: true})
		got := scrollAltRun(t, s, cmd+" "+id)
		keys := scrollAltKeys(fake)
		if len(keys) != 1 || len(keys[0]) != 1 || keys[0][0] != want {
			t.Errorf("%s sent %v, want [[%s]]", cmd, keys, want)
		}
		if got != "["+id+"] "+strings.TrimPrefix(cmd, "tmux-") {
			t.Errorf("%s reply = %q", cmd, got)
		}
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestScrollAltPageKeysOnPlainOutputUseCopyMode(t *testing.T) {
	for cmd, want := range map[string]string{"tmux-page-up": "page-up", "tmux-page-down": "page-down"} {
		s, fake, id := scrollAltFixture(t, session.FakeScreenState{})
		scrollAltRun(t, s, cmd+" "+id)
		keys := scrollAltKeys(fake)
		if len(keys) != 1 || strings.Join(keys[0], " ") != "-X "+want {
			t.Errorf("%s sent %v, want [[-X %s]]", cmd, keys, want)
		}
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestScrollAltPageKeysInCopyModeStayInCopyMode(t *testing.T) {
	for cmd, want := range map[string]string{"tmux-page-up": "page-up", "tmux-page-down": "page-down"} {
		s, fake, id := scrollAltFixture(t, session.FakeScreenState{AlternateOn: true, InMode: true})
		scrollAltRun(t, s, cmd+" "+id)
		keys := scrollAltKeys(fake)
		if len(keys) != 1 || strings.Join(keys[0], " ") != "-X "+want {
			t.Errorf("%s sent %v, want [[-X %s]]", cmd, keys, want)
		}
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestScrollAltCopyModeWhenAlreadyInCopyModeIsEntered(t *testing.T) {
	s, fake, id := scrollAltFixture(t, session.FakeScreenState{AlternateOn: true, InMode: true})
	scrollAltRun(t, s, "tmux-copy-mode "+id)
	if fake.Count("copy-mode") != 1 {
		t.Errorf("copy-mode calls = %d, want 1", fake.Count("copy-mode"))
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestScrollAltExitCancelsCopyModeOnly(t *testing.T) {
	s, fake, id := scrollAltFixture(t, session.FakeScreenState{InMode: true})
	got := scrollAltRun(t, s, "tmux-scroll-exit "+id)
	keys := scrollAltKeys(fake)
	if len(keys) != 1 || strings.Join(keys[0], " ") != "-X cancel" {
		t.Errorf("exit sent %v, want [[-X cancel]]", keys)
	}
	if got != "["+id+"] scroll mode left" {
		t.Errorf("reply = %q", got)
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestScrollAltExitOutsideCopyModeSendsNothing(t *testing.T) {
	s, fake, id := scrollAltFixture(t, session.FakeScreenState{AlternateOn: true})
	got := scrollAltRun(t, s, "tmux-scroll-exit "+id)
	if keys := scrollAltKeys(fake); len(keys) != 0 {
		t.Errorf("exit sent %v outside copy-mode, want nothing", keys)
	}
	if got != "["+id+"] not in scroll mode" {
		t.Errorf("reply = %q", got)
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestScrollAltUnknownSessionIsNotFound(t *testing.T) {
	s, fake, _ := scrollAltFixture(t, session.FakeScreenState{})
	for _, cmd := range []string{"tmux-copy-mode", "tmux-page-up", "tmux-page-down", "tmux-scroll-exit"} {
		if got := scrollAltRun(t, s, cmd+" nope"); got != "Session nope not found" {
			t.Errorf("%s reply = %q", cmd, got)
		}
	}
	if len(fake.CallsSnapshot()) != 0 {
		t.Errorf("tmux was called for an unknown session: %v", fake.CallsSnapshot())
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestScrollAltFailedKeySendIsReportedAsAnError(t *testing.T) {
	for _, cmd := range []string{"tmux-copy-mode", "tmux-page-up", "tmux-page-down", "tmux-scroll-exit"} {
		st := session.FakeScreenState{InMode: cmd == "tmux-scroll-exit"}
		s, fake, id := scrollAltFixture(t, st)
		fake.FailNextOp = map[string]int{"pane-keys": 1, "copy-mode": 1}
		if got := scrollAltRun(t, s, cmd+" "+id); !strings.HasPrefix(got, "Error: ") {
			t.Errorf("%s reply = %q, want an error", cmd, got)
		}
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestScrollAltUnreadableScreenStateKeepsTheCopyModePath(t *testing.T) {
	s, fake, id := scrollAltFixture(t, session.FakeScreenState{AlternateOn: true})
	fake.FailNextOp = map[string]int{"screen-state": 1}
	got := scrollAltRun(t, s, "tmux-copy-mode "+id)
	if fake.Count("copy-mode") != 1 || got != "["+id+"] Copy mode entered" {
		t.Errorf("reply = %q, copy-mode calls = %d, want the copy-mode path", got, fake.Count("copy-mode"))
	}
}
