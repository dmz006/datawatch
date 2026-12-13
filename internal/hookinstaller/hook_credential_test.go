package hookinstaller

// Source: docs/howto/claude-hooks.md, the hook script sends the session's own credential.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// hookScriptSandbox installs the script beside a curl that records its
// arguments; send runs it with only PATH, HOME and env.
func hookScriptSandbox(t *testing.T) (sprint string, send func(env ...string) string) {
	t.Helper()
	dir, bin := t.TempDir(), t.TempDir()
	if err := Install(dir, "host-abcd", "http://127.0.0.1:1", ""); err != nil {
		t.Fatal(err)
	}
	args := filepath.Join(bin, "args")
	curl := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + args + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(curl), 0o700); err != nil {
		t.Fatal(err)
	}
	sprint = filepath.Join(dir, ".claude", "sprint")
	send = func(env ...string) string {
		t.Helper()
		cmd := exec.Command("bash", filepath.Join(sprint, "post-event.sh"), "Stop")
		cmd.Env = append([]string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "HOME=" + dir}, env...)
		if err := cmd.Run(); err != nil {
			t.Fatalf("hook script: %v", err)
		}
		got, err := os.ReadFile(args)
		if err != nil {
			t.Fatal("the script did not call curl")
		}
		return string(got)
	}
	return sprint, send
}

func TestHookScriptSendsTheSessionsOwnCredential(t *testing.T) {
	sprint, send := hookScriptSandbox(t)

	if !strings.Contains(send("DATAWATCH_HOOK_TOKEN=own-value"), "Authorization: Bearer own-value\n") {
		t.Error("the session's credential is not sent")
	}
	if strings.Contains(send(), "Authorization") {
		t.Error("a session with no credential sent a header")
	}
	f, err := os.OpenFile(filepath.Join(sprint, ".dw-env"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("TOKEN=from-the-file\n")
	_ = f.Close()
	if !strings.Contains(send("DATAWATCH_HOOK_TOKEN=own-value"), "Authorization: Bearer own-value\n") {
		t.Error("the folder's .dw-env wins over the session's credential")
	}
}

func TestHookScriptTokenFallback(t *testing.T) {
	t.Run("the session's credential comes first", func(t *testing.T) {
		_, send := hookScriptSandbox(t)
		got := send("DATAWATCH_HOOK_TOKEN=own-value", "TOKEN=exported-value")
		if !strings.Contains(got, "Authorization: Bearer own-value\n") {
			t.Error("the session's credential is not sent")
		}
		if strings.Contains(got, "exported-value") {
			t.Error("the exported TOKEN was sent beside the session's credential")
		}
	})
	t.Run("an exported TOKEN is the fallback", func(t *testing.T) {
		_, send := hookScriptSandbox(t)
		if !strings.Contains(send("TOKEN=exported-value"), "Authorization: Bearer exported-value\n") {
			t.Error("the exported TOKEN is not sent")
		}
	})
	t.Run("neither sends no header", func(t *testing.T) {
		_, send := hookScriptSandbox(t)
		if strings.Contains(send(), "Authorization") {
			t.Error("a header was sent with nothing set")
		}
	})
}
