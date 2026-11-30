package session

import (
	"context"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// An ollama session is chat whatever the start request asks for.
func TestOllamaSessionIsChatWhateverTheRequestSays(t *testing.T) {
	for _, mode := range []string{"terminal", "log", "chat", ""} {
		mgr, fake := newTestManagerWithFake(t)
		opt := &StartOptions{
			Backend:    "ollama",
			OutputMode: mode,
			LaunchFn: func(_ context.Context, _, tmuxSession, _, _ string) error {
				_ = fake.NewSessionWithSize(tmuxSession, 80, 24)
				_ = fake.PipeOutput(tmuxSession, "/dev/null")
				return nil
			},
		}
		sess, err := mgr.Start(context.Background(), "hello", "", t.TempDir(), opt)
		if err != nil {
			t.Fatalf("request mode %q: Start: %v", mode, err)
		}
		saved, ok := mgr.GetSession(sess.FullID)
		if !ok {
			t.Fatalf("request mode %q: session not saved", mode)
		}
		if saved.OutputMode != "chat" {
			t.Errorf("request mode %q: session output_mode = %q, want chat", mode, saved.OutputMode)
		}
	}
}

// A session stored with an older ollama terminal or log view is read as chat.
func TestOllamaStoredSessionViewReadAsChat(t *testing.T) {
	for _, stored := range []string{"terminal", "log"} {
		mgr, _ := newTestManagerWithFake(t)
		mgr.SetConfig(&config.Config{})
		sess := &Session{
			ID: "ol01", FullID: "testhost-ol01", Hostname: "testhost",
			TmuxSession: "cs-testhost-ol01", BackendFamily: "ollama",
			OutputMode: stored, State: StateRunning,
		}
		if err := mgr.SaveSession(sess); err != nil {
			t.Fatal(err)
		}
		mgr.BackfillOutputMode()
		saved, ok := mgr.GetSession(sess.FullID)
		if !ok || saved.OutputMode != "chat" {
			t.Errorf("stored %q: output_mode = %v, want chat", stored, saved)
		}
	}
}
