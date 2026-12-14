package auth

// Source: docs/howto/claude-hooks.md, each Claude session carries a hook-report credential.

import (
	"path/filepath"
	"testing"
)

func TestSweepKeepsTheHookCredentialOfALiveSession(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens.json")
	st, err := NewSessionTokenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	mint := func(owner string) string {
		tok, err := st.Mint(owner, []string{"x"})
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	own, hook, gone := mint("host-aa"), mint("hook:host-aa"), mint("hook:host-gone")
	if own == hook {
		t.Fatal("the two credentials of one session are the same")
	}
	swept, err := st.SweepOrphans([]string{"host-aa"})
	if err != nil {
		t.Fatal(err)
	}
	// A restarted daemon reads the file; the running session keeps what it holds.
	again, err := NewSessionTokenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []*SessionTokenStore{st, again} {
		if s.SessionIDForToken(hook) != "hook:host-aa" || s.SessionIDForToken(own) != "host-aa" {
			t.Error("a live session lost a credential in the sweep")
		}
		if s.SessionIDForToken(gone) != "" {
			t.Error("the hook credential of a session that is gone was kept")
		}
	}
	if swept != 1 {
		t.Errorf("swept = %d, want 1", swept)
	}
	// The end of a session revokes the two together.
	if err := st.RevokeSession("host-aa"); err != nil {
		t.Fatal(err)
	}
	if st.SessionIDForToken(own) != "" || st.SessionIDForToken(hook) != "" {
		t.Error("an ended session kept a credential")
	}
}
