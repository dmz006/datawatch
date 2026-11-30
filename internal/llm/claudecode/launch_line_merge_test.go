package claudecode

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The one typed line does two jobs: it turns suggestions off for the agent it
// starts, and it prints the failure line instead of the completion line for a
// non-zero exit. Run in a real shell, every launch form does both, and the
// shell left behind does not keep the setting.
func TestLaunchLineHasSuggestionsOffAndStillTellsAFailedRun(t *testing.T) {
	const name = "CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION"
	agent := filepath.Join(t.TempDir(), "made-up-claude")
	script := "#!/bin/sh\necho \"${" + name + "-unset}\" >>\"$FAKE_SEEN\"\nexit \"$FAKE_RC\"\n"
	if err := os.WriteFile(agent, []byte(script), 0o755); err != nil { //nolint:gosec // test fixture must be executable
		t.Fatal(err)
	}
	for form, tc := range map[string]struct {
		resume bool
		task   string
	}{
		"interactive": {},
		"with a task": {task: "made-up task"},
		"resume":      {resume: true},
	} {
		for rc, want := range map[string]string{
			"0": "DATAWATCH_COMPLETE: claude done",
			"3": "DATAWATCH_CLAUDE_FAILED: claude exited with status 3",
		} {
			t.Run(form+"/exit "+rc, func(t *testing.T) {
				argv := startFakeTmux(t, false)
				b := NewWithOptions(agent, false, false).(*Backend)
				var err error
				if tc.resume {
					err = b.LaunchResume(context.Background(), tc.task, "cs-bothjobs", t.TempDir(), "/nonexistent/log", "bothjobs-abcd")
				} else {
					err = b.Launch(context.Background(), tc.task, "cs-bothjobs", t.TempDir(), "/nonexistent/log")
				}
				if err != nil {
					t.Fatal(err)
				}
				seen := filepath.Join(t.TempDir(), "seen")
				run := exec.Command("sh", "-c", recordedCmd(t, argv)+`; echo "shell keeps: ${`+name+`-unset}"`)
				env := []string{"FAKE_RC=" + rc, "FAKE_SEEN=" + seen}
				for _, kv := range os.Environ() {
					if !strings.HasPrefix(kv, name+"=") {
						env = append(env, kv)
					}
				}
				run.Env = env
				out, _ := run.CombinedOutput()
				if got := strings.TrimSpace(string(out)); got != want+"\nshell keeps: unset" {
					t.Errorf("shell printed %q, want %q and nothing kept", got, want)
				}
				got, err := os.ReadFile(seen)
				if err != nil || len(strings.Fields(string(got))) == 0 {
					t.Fatalf("the agent did not run: %v", err)
				}
				for _, v := range strings.Fields(string(got)) {
					if v != "false" {
						t.Errorf("an agent started with %s=%s, want false", name, v)
					}
				}
			})
		}
	}
}
