package session

import (
	"errors"
	"strings"
	"testing"
)

const chatText = "please summarize the notes"

// chatPane is a session of a chat backend for which no model conversation is
// loaded, with the given processes on its terminal.
func chatPane(t *testing.T, family, outputMode string, procs []paneProc) (*Manager, *FakeTmux, *Session) {
	t.Helper()
	mgr, fake, sess := guardFixture(t, "$ ", procs)
	sess.BackendFamily, sess.OutputMode = family, outputMode
	sess.State = StateRunning
	if err := mgr.SaveSession(sess); err != nil {
		t.Fatal(err)
	}
	return mgr, fake, sess
}

func TestChatTextIsNotTypedIntoShell(t *testing.T) {
	otherShell := []paneProc{{pid: guardShellPID, ppid: 1, pgid: guardShellPID, tpgid: guardShellPID, tty: guardTTY, comm: "unknownsh"}}
	panes := map[string][]paneProc{
		"bare shell":                paneBareShell,
		"background job only":       paneLeftover,
		"process list unreadable":   nil,
		"pane shell not recognised": otherShell,
	}
	for _, family := range []string{"ollama", "openwebui"} {
		for _, mode := range []string{"terminal", "log", "chat"} {
			for name, procs := range panes {
				for _, source := range []string{"web", "signal", "channel-task", "mcp-tool"} {
					t.Run(strings.Join([]string{family, mode, name, source}, "/"), func(t *testing.T) {
						mgr, fake, sess := chatPane(t, family, mode, procs)
						var err error
						if source == "mcp-tool" {
							err = mgr.SendToolInput(sess.FullID, chatText, "mcp")
						} else {
							err = mgr.SendInput(sess.FullID, chatText, source)
						}
						if !errors.Is(err, ErrNoChatRoute) {
							t.Errorf("err = %v, want ErrNoChatRoute", err)
						}
						if got := typed(fake); len(got) != 0 {
							t.Errorf("typed into the pane: %q", got)
						}
						if got, _ := mgr.GetSession(sess.FullID); got.InputCount != 0 {
							t.Errorf("InputCount = %d for input that was refused", got.InputCount)
						}
					})
				}
			}
		}
	}
}

// The chat view already shows the person's message, so it says why that
// message went nowhere.
func TestChatTextRefusalIsShownInChat(t *testing.T) {
	mgr, _, sess := chatPane(t, "ollama", "chat", paneBareShell)
	var chat []string
	mgr.SetOnChatMessage(func(_, role, content string, _ bool) { chat = append(chat, role+": "+content) })
	_ = mgr.SendInput(sess.FullID, chatText, "web")
	want := []string{"user: " + chatText, "system: " + ErrNoChatRoute.Error()}
	if strings.Join(chat, "\n") != strings.Join(want, "\n") {
		t.Errorf("chat = %q, want %q", chat, want)
	}
}

// A program a person started in the pane reads the keyboard, not the shell,
// and other backends are not chat backends.
func TestChatShellGuardLeavesOtherTypingAlone(t *testing.T) {
	cases := []struct {
		name, family string
		procs        []paneProc
	}{
		{"ollama, a program reads the keyboard", "ollama", paneAgent},
		{"openwebui, a program reads the keyboard", "openwebui", paneAgent},
		{"shell backend at its prompt", "shell", paneBareShell},
		{"another backend at a prompt", "aider", paneBareShell},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr, fake, sess := chatPane(t, tc.family, "terminal", tc.procs)
			if err := mgr.SendInput(sess.FullID, chatText, "web"); err != nil {
				t.Fatalf("SendInput: %v", err)
			}
			if !typedContains(fake, chatText) {
				t.Errorf("text was not typed: %q", typed(fake))
			}
		})
	}
}
