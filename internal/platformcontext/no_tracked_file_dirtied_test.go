package platformcontext_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/platformcontext"
	"github.com/dmz006/datawatch/internal/session"
)

// Design piece 50: a start dirties no tracked file; docs/howto/automata-rules-and-context.md keeps the rules file the operator's.
func TestStartingASessionLeavesNoTrackedRulesFileModified(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	proj := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", proj, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	files := map[string]string{"AGENT.md": "# Rules\nUse tests.\n", "CLAUDE.md": "# Claude\nBe brief.\n"}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(proj, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	git("commit", "-q", "-m", "base")

	sess := &session.Session{ID: "ab12", FullID: "host-ab12", Hostname: "host", Task: "t", ProjectDir: proj, BackendFamily: "claude-code"}
	tr, err := session.NewTracker(t.TempDir(), sess)
	if err != nil {
		t.Fatal(err)
	}
	opts := session.GuardrailsOptions{MemoryEnabled: true, RTKEnabled: true, CrossSessionEnabled: true, PlatformContextEnabled: true}
	if err := tr.WriteSessionGuardrails("", sess, opts); err != nil {
		t.Fatal(err)
	}

	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(proj, name))
		if err != nil || string(got) != want {
			t.Errorf("%s changed by the start: err=%v got=%q want=%q", name, err, got, want)
		}
	}
	local, err := os.ReadFile(filepath.Join(proj, "CLAUDE.local.md"))
	if err != nil || !strings.Contains(string(local), platformcontext.PlatformContext[:20]) {
		t.Errorf("platform context not delivered through CLAUDE.local.md: err=%v", err)
	}
	if !sess.PlatformContextLocalFile {
		t.Error("PlatformContextLocalFile not set")
	}
}
