package session

// Source: docs/howto/claude-hooks.md, each Claude session carries a hook-report credential.

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/auth"
)

// envFake keeps the values given to set-environment, which FakeTmux drops.
type envFake struct {
	*FakeTmux
	env map[string]map[string]string
}

func (f *envFake) SetEnvironment(session string, env map[string]string) error {
	if f.env[session] == nil {
		f.env[session] = map[string]string{}
	}
	maps.Copy(f.env[session], env)
	return f.FakeTmux.SetEnvironment(session, env)
}

func TestClaudeSessionGetsAHookCredentialBesideItsChannelOne(t *testing.T) {
	const name = "DATAWATCH_HOOK_TOKEN"
	mgr, fake := newTestManagerWithFake(t)
	rec := &envFake{FakeTmux: fake, env: map[string]map[string]string{}}
	mgr.tmux = rec
	st, err := auth.NewSessionTokenStore("")
	if err != nil {
		t.Fatal(err)
	}
	stub := &claudeModelStubBackend{}
	mgr.backendObj, mgr.launchFn = stub, stub.Launch
	start := func(backend string) *Session {
		t.Helper()
		sess, err := mgr.Start(context.Background(), "task", "g1", t.TempDir(), &StartOptions{
			Backend: backend, LaunchFn: stub.Launch, BackendObj: stub, Model: "haiku",
			Env: map[string]string{name: "from-the-profile", "KEPT": "yes"},
		})
		if err != nil {
			t.Fatalf("start %s: %v", backend, err)
		}
		if rec.env[sess.TmuxSession]["KEPT"] != "yes" {
			t.Fatalf("%s: the rest of the profile environment is lost", backend)
		}
		return sess
	}

	if got := rec.env[start("claude-code").TmuxSession][name]; got != "" {
		t.Fatal("with no minter wired the pane still got a value from the profile")
	}
	mgr.SetSessionTokenMinter(st)

	if got := rec.env[start("not-claude").TmuxSession][name]; got != "" {
		t.Fatal("a session that is not claude-code got a hook credential")
	}

	sess := start("claude-code")
	channel, err := st.Mint(sess.FullID, []string{"sessions:read"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(when string) string {
		t.Helper()
		tok := rec.env[sess.TmuxSession][name]
		if st.SessionIDForToken(tok) != "hook:"+sess.FullID {
			t.Fatalf("%s: the pane holds no hook credential of this session", when)
		}
		if caps, _ := st.CapsForToken(tok); len(caps) != 1 || caps[0] != "sessions:hook_event" {
			t.Fatalf("%s: capabilities %v", when, caps)
		}
		if st.SessionIDForToken(channel) != sess.FullID {
			t.Fatalf("%s: the session's own credential no longer works", when)
		}
		return tok
	}
	first := check("start")

	if err := mgr.Kill(sess.FullID); err != nil {
		t.Fatal(err)
	}
	delete(rec.env, sess.TmuxSession)
	if _, err := mgr.Restart(context.Background(), sess.FullID); err != nil {
		t.Fatal(err)
	}
	if check("restart") == first {
		t.Error("a restart typed the old credential into the new pane")
	}

	// A subprocess has no pane, so its profile environment takes another road.
	profile := map[string]string{name: "from-the-profile", "KEPT": "yes"}
	sub := &Session{FullID: "host-sub1"}
	mgr.prepareSubprocessEnv(sub, profile)
	got := strings.Join(mgr.takeSubprocessEnv(sub.FullID), "\n")
	if !strings.Contains(got, "KEPT=yes") || strings.Contains(got, name+"=") {
		t.Error("a subprocess got the hook credential name from its profile, or lost the rest")
	}
	// The map handed in can be the configured profile's own.
	mgr.setProfileEnv(sess, profile)
	if profile[name] != "from-the-profile" {
		t.Error("the configured profile was edited in place")
	}
}
