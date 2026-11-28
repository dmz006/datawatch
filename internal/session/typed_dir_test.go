package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestStartRefusesControlKeyInProjectDir(t *testing.T) {
	mgr, fake := newTestManagerWithFake(t)
	launched := 0
	mgr.SetLLMBackend("stand-in", func(context.Context, string, string, string, string) error {
		launched++
		return nil
	})
	dir := filepath.Join(t.TempDir(), "a\x03b")
	_, err := mgr.Start(context.Background(), "hi", "", dir)
	if !errors.Is(err, ErrControlCharInDir) {
		t.Fatalf("err = %v, want ErrControlCharInDir", err)
	}
	if launched != 0 || len(fake.CallsSnapshot()) != 0 {
		t.Errorf("a refused start reached the pane: launched=%d calls=%+v", launched, fake.CallsSnapshot())
	}
	if _, serr := os.Stat(dir); serr == nil {
		t.Error("a refused start created the folder")
	}

	// Quotes and shell characters are ordinary folder names.
	if _, err := mgr.Start(context.Background(), "hi", "", filepath.Join(t.TempDir(), "bob's $(old) é dir")); err != nil {
		t.Fatalf("ordinary folder name refused: %v", err)
	}
}

func TestRestartRefusesControlKeyInStoredProjectDir(t *testing.T) {
	mgr, fake := newTestManagerWithFake(t)
	launched := 0
	mgr.SetLLMBackend("stand-in", func(context.Context, string, string, string, string) error {
		launched++
		return nil
	})
	_ = mgr.SaveSession(&Session{
		ID: "cc01", FullID: "testhost-cc01", TmuxSession: "cs-cc01",
		State: StateKilled, ProjectDir: "/tmp/a\x15b",
	})
	if _, err := mgr.Restart(context.Background(), "testhost-cc01"); !errors.Is(err, ErrControlCharInDir) {
		t.Fatalf("err = %v, want ErrControlCharInDir", err)
	}
	if launched != 0 || len(fake.CallsSnapshot()) != 0 {
		t.Errorf("a refused restart touched the pane: launched=%d calls=%+v", launched, fake.CallsSnapshot())
	}
	if got, _ := mgr.GetSession("testhost-cc01"); got.State != StateKilled {
		t.Errorf("state = %s, want it unchanged", got.State)
	}
}
