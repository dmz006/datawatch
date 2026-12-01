package shell

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOneTimeShellIsTheInteractiveFormOnly(t *testing.T) {
	t.Setenv("SHELL", "/bin/bash")
	for _, script := range []string{"", "/usr/bin/zsh"} {
		if got, ok := New(script).(*Backend).OneTimeShell(); !ok || got != "/bin/bash" {
			t.Errorf("script %q: got %q %v, want the interactive shell", script, got, ok)
		}
	}
	if _, ok := New("/opt/run-task.sh").(*Backend).OneTimeShell(); ok {
		t.Error("a configured script gets its task at launch: not a one-time shell")
	}
}

// runLine runs the typed line the way the pane's shell reads it.
func runLine(t *testing.T, task string) (output, taskFile string) {
	t.Helper()
	dir := t.TempDir()
	line, file, err := OneTimeLine("/bin/bash", dir, "cs-host-ab12", task, "tok123")
	if err != nil {
		t.Fatalf("OneTimeLine: %v", err)
	}
	if line == "" || strings.ContainsAny(line, "\n\r\t") {
		t.Fatalf("typed line must be one printable line, got %q", line)
	}
	for _, v := range []string{VerdictDoneLine("tok123"), VerdictFailedLine("tok123")} {
		if v == "" || !strings.Contains(v, "tok123") {
			t.Fatalf("verdict line %q must carry the run's token", v)
		}
		if strings.Contains(line, v) {
			t.Fatalf("the typed line holds the verdict %q, so its echo would end the session: %q", v, line)
		}
	}
	cmd := exec.Command("/bin/bash", "-c", line)
	cmd.Dir = dir
	out, _ := cmd.CombinedOutput()
	if file != "" {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("the task file is left behind: %v", err)
		}
	}
	return string(out), file
}

func TestOneTimeLineReportsTheCommandsOwnExit(t *testing.T) {
	done, failed := VerdictDoneLine("tok123"), VerdictFailedLine("tok123")
	for _, tc := range []struct {
		task string
		ok   bool
	}{
		{"true", true}, {"false", false}, {"exit 3", false}, {"false; true", true}, {"true; false", false},
		{"no-such-command-xyz", false}, {"echo 'unclosed", false}, {"true # trailing note", true},
		{"-x-looks-like-a-flag", false}, {"exit 0", true},
	} {
		out, _ := runLine(t, tc.task)
		want, not := done, failed
		if !tc.ok {
			want, not = failed, done
		}
		if !strings.Contains(out, want+"\n") || strings.Contains(out, not) {
			t.Errorf("task %q: want verdict %q, got output %q", tc.task, want, out)
		}
	}
}

func TestOneTimeLineHandsOverTheCommandAsWritten(t *testing.T) {
	for name, task := range map[string]string{
		"quotes":  `printf '%s\n' "it's !x $((1+1)) 'q'" > got`,
		"lines":   "printf 'a\\n' > got\nprintf 'b\\n' >> got",
		"tab":     "printf 'a\tb\\n' > got",
		"unicode": "printf 'héllo ✓\\n' > got",
		"long":    "echo " + strings.Repeat("x", 20000) + " > got",
	} {
		ref := t.TempDir()
		c := exec.Command("/bin/bash", "-c", task)
		c.Dir = ref
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%s: reference run: %v %s", name, err, out)
		}
		want, _ := os.ReadFile(filepath.Join(ref, "got"))
		dir := t.TempDir()
		line, file, err := OneTimeLine("/bin/bash", dir, "cs-host-ab12", task, "tok123")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(line) > 16*1024 {
			t.Errorf("%s: typed line is %d bytes", name, len(line))
		}
		run := exec.Command("/bin/bash", "-c", line)
		run.Dir = dir
		out, _ := run.CombinedOutput()
		got, _ := os.ReadFile(filepath.Join(dir, "got"))
		if string(got) != string(want) || !strings.Contains(string(out), VerdictDoneLine("tok123")) {
			t.Errorf("%s: got %q want %q (output %.300q, file %q)", name, got, want, out, file)
		}
	}
	if _, _, err := OneTimeLine("/bin/bash", t.TempDir(), "cs-x", "a\x00b", "tok123"); err == nil {
		t.Error("a command holding NUL cannot be an argument and must be refused")
	}
}
