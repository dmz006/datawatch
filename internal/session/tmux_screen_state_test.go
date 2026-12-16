package session

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func screenStateServer(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "g-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("TMUX_TMPDIR", dir)
	if err := TmuxCommand("start-server").Run(); err != nil {
		t.Skipf("tmux not usable here: %v", err)
	}
	sock := filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()), "default")
	t.Cleanup(func() { _ = TmuxCommand("-S", sock, "kill-server").Run() })
	return dir
}

func screenStatePane(t *testing.T, name, script string) {
	t.Helper()
	if out, err := TmuxCommand("new-session", "-d", "-s", name, "-x", "80", "-y", "24", "sh", "-c", script).CombinedOutput(); err != nil {
		t.Skipf("tmux not usable here: %v %s", err, out)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestPaneScreenStateInlineOutputIsNotAlternate(t *testing.T) {
	screenStateServer(t)
	screenStatePane(t, "inline", "seq 1 30; sleep 60")
	tm := &TmuxManager{}
	waitFor(t, "30 lines printed", func() bool {
		out, _ := tm.CapturePaneVisible("inline")
		return strings.Contains(out, "30")
	})
	alt, mode, err := tm.PaneScreenState("inline")
	if err != nil || alt || mode {
		t.Fatalf("PaneScreenState = alternateOn %v inMode %v err %v, want false false nil", alt, mode, err)
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestPaneScreenStateFullScreenProgramIsAlternate(t *testing.T) {
	screenStateServer(t)
	screenStatePane(t, "alt", `printf '\033[?1049hfull-screen\n'; sleep 60`)
	tm := &TmuxManager{}
	waitFor(t, "alternate screen on", func() bool {
		alt, _, err := tm.PaneScreenState("alt")
		return err == nil && alt
	})
	alt, mode, err := tm.PaneScreenState("alt")
	if err != nil || !alt || mode {
		t.Fatalf("PaneScreenState = alternateOn %v inMode %v err %v, want true false nil", alt, mode, err)
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestPaneScreenStateCopyModeIsInMode(t *testing.T) {
	screenStateServer(t)
	screenStatePane(t, "mode", "seq 1 30; sleep 60")
	tm := &TmuxManager{}
	waitFor(t, "30 lines printed", func() bool {
		out, _ := tm.CapturePaneVisible("mode")
		return strings.Contains(out, "30")
	})
	if err := tm.EnterCopyMode("mode"); err != nil {
		t.Fatal(err)
	}
	alt, mode, err := tm.PaneScreenState("mode")
	if err != nil || alt || !mode {
		t.Fatalf("PaneScreenState = alternateOn %v inMode %v err %v, want false true nil", alt, mode, err)
	}
	if err := tm.SendPaneKeys("mode", "-X", "cancel"); err != nil {
		t.Fatal(err)
	}
	if _, mode, err := tm.PaneScreenState("mode"); err != nil || mode {
		t.Fatalf("after -X cancel: inMode %v err %v, want false nil", mode, err)
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestPaneScreenStatePageKeysReachTheFullScreenProgramUntouched(t *testing.T) {
	dir := screenStateServer(t)
	out := filepath.Join(dir, "keys.txt")
	ready := filepath.Join(dir, "ready")
	script := fmt.Sprintf(`printf '\033[?1049h\033[?1000h'; stty raw -echo; : > %s; while :; do dd bs=1 count=4 2>/dev/null | od -An -c >> %s; done`, ready, out)
	screenStatePane(t, "app", script)
	tm := &TmuxManager{}
	waitFor(t, "program ready on the alternate screen", func() bool {
		if _, err := os.Stat(ready); err != nil {
			return false
		}
		alt, _, err := tm.PaneScreenState("app")
		return err == nil && alt
	})
	got := func() string {
		b, _ := os.ReadFile(out)
		return strings.Join(strings.Fields(string(b)), " ")
	}
	if err := tm.SendPaneKeys("app", "PPage"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "Page Up bytes", func() bool { return got() != "" })
	if want := "033 [ 5 ~"; got() != want {
		t.Fatalf("program read %q after PPage, want %q", got(), want)
	}
	if err := tm.SendPaneKeys("app", "NPage"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "Page Down bytes", func() bool { return strings.Contains(got(), "6") })
	if want := "033 [ 5 ~ 033 [ 6 ~"; got() != want {
		t.Fatalf("program read %q after NPage, want %q", got(), want)
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestPaneScreenStateManagerResolvesTheSessionAndRefusesOthers(t *testing.T) {
	mgr, fake := newTestManagerWithFake(t)
	_ = mgr.SaveSession(&Session{ID: "aa01", FullID: "testhost-aa01", TmuxSession: "cs-aa01", State: StateRunning, UpdatedAt: time.Now()})
	_ = mgr.SaveSession(&Session{ID: "bb02", FullID: "testhost-bb02", State: StateRunning, UpdatedAt: time.Now()})
	fake.ScreenState = map[string]FakeScreenState{"cs-aa01": {AlternateOn: true}}
	for _, id := range []string{"testhost-aa01", "aa01"} {
		alt, mode, err := mgr.PaneScreenState(id)
		if err != nil || !alt || mode {
			t.Errorf("PaneScreenState(%s) = %v %v %v, want true false nil", id, alt, mode, err)
		}
	}
	if err := mgr.EnterCopyMode("aa01"); err != nil || fake.LastCall("copy-mode").Session != "cs-aa01" {
		t.Errorf("EnterCopyMode: err %v, call %+v", err, fake.LastCall("copy-mode"))
	}
	if err := mgr.SendPaneKeys("aa01", "PPage"); err != nil || fake.LastCall("pane-keys").Session != "cs-aa01" {
		t.Errorf("SendPaneKeys: err %v, call %+v", err, fake.LastCall("pane-keys"))
	}
	for _, id := range []string{"nope", "bb02"} {
		if _, _, err := mgr.PaneScreenState(id); err == nil {
			t.Errorf("PaneScreenState(%s) = nil error, want a refusal", id)
		}
		if err := mgr.EnterCopyMode(id); err == nil {
			t.Errorf("EnterCopyMode(%s) = nil error, want a refusal", id)
		}
		if err := mgr.SendPaneKeys(id, "PPage"); err == nil {
			t.Errorf("SendPaneKeys(%s) = nil error, want a refusal", id)
		}
	}
	if n := fake.Count("copy-mode") + fake.Count("pane-keys"); n != 2 {
		t.Errorf("tmux calls = %d, want 2 (refused ids must not reach tmux)", n)
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestPaneScreenStateUnknownPaneIsAnError(t *testing.T) {
	screenStateServer(t)
	if alt, mode, err := (&TmuxManager{}).PaneScreenState("no-such-pane"); err == nil || alt || mode {
		t.Fatalf("PaneScreenState = %v %v %v, want false false and an error", alt, mode, err)
	}
}

// Source: docs/howto/sessions-deep-dive.md, "Scroll" (terminal toolbar list): Page Up and Page Down scroll what the operator is looking at, and leaving scroll mode returns to the live screen
func TestPaneScreenStateOddAnswerIsAnError(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "tmux")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if alt, mode, err := (&TmuxManager{}).PaneScreenState("any"); err == nil || alt || mode {
		t.Fatalf("PaneScreenState = %v %v %v, want false false and an error for a one-field answer", alt, mode, err)
	}
}
