package claudecode

import (
	"context"
	"regexp"
	"strings"
	"testing"
)

// Claude Code's grey free-text suggestion stands in the input box and, with
// NO_COLOR=1, looks like typed text, so messages would wait behind it. Every
// claude a datawatch launch line runs has it turned off, for that command only.
func TestLaunchedClaudeHasPromptSuggestionsOff(t *testing.T) {
	const off = "CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION=false"
	// An assignment in front of the command: never exported into the shell.
	run := regexp.MustCompile(regexp.QuoteMeta(off) + ` NO_COLOR=1 claude `)
	for name, tc := range map[string]struct {
		launch func(*Backend) error
		runs   int // claude commands on the line
	}{
		"interactive": {func(b *Backend) error {
			return b.Launch(context.Background(), "", "cs-sugg-a", t.TempDir(), "/nonexistent/log")
		}, 1},
		"with a task": {func(b *Backend) error {
			return b.Launch(context.Background(), "a made-up task", "cs-sugg-b", t.TempDir(), "/nonexistent/log")
		}, 1},
		"resume and its fallback": {func(b *Backend) error {
			return b.LaunchResume(context.Background(), "", "cs-sugg-c", t.TempDir(), "/nonexistent/log", "some-name")
		}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			argv := startFakeTmux(t, false)
			if err := tc.launch(backendOf()); err != nil {
				t.Fatal(err)
			}
			cmd := recordedCmd(t, argv)
			if got := len(run.FindAllString(cmd, -1)); got != tc.runs {
				t.Errorf("%d of %d claude commands run with suggestions off:\n%s", got, tc.runs, cmd)
			}
			if strings.Contains(cmd, "export ") {
				t.Errorf("the setting is exported into the pane's shell:\n%s", cmd)
			}
		})
	}
}
