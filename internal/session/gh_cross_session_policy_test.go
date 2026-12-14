// Cross-Session Communication Rule (operator policy, 2026-10-09) —
// steers spawned claude-code sessions toward datawatch's own audited
// memory/discussion/reply MCP tools instead of Claude Code's native
// cross-session messaging, for anything that should be audited or
// might cross a host/container boundary. Mirrors the existing
// Memory/RTK guardrails-injection pattern.

package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
)

func newGuardrailsTestSession(dataDir, projectDir string) (*Tracker, *Session, error) {
	sess := &Session{
		FullID:        "host-cccc",
		Task:          "some task",
		ProjectDir:    projectDir,
		Hostname:      "host",
		BackendFamily: "claude-code",
		CreatedAt:     time.Now(),
	}
	tr, err := NewTracker(dataDir, sess)
	return tr, sess, err
}

// crossSessionStarts runs one session start per option set in a fresh project
// folder and returns what CLAUDE.local.md then holds.
func crossSessionStarts(t *testing.T, starts ...GuardrailsOptions) string {
	t.Helper()
	dataDir, projectDir := t.TempDir(), t.TempDir()
	for _, opts := range starts {
		tr, sess, err := newGuardrailsTestSession(dataDir, projectDir)
		if err != nil {
			t.Fatal(err)
		}
		if err := tr.WriteSessionGuardrails("", sess, opts); err != nil {
			t.Fatal(err)
		}
	}
	body, err := os.ReadFile(filepath.Join(projectDir, "CLAUDE.local.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestWriteSessionGuardrails_CrossSessionPolicy_AppendedWhenEnabled(t *testing.T) {
	s := crossSessionStarts(t, GuardrailsOptions{CrossSessionEnabled: true})
	if !strings.Contains(s, "Cross-Session Communication Rule") {
		t.Fatalf("expected the policy section in CLAUDE.local.md, got:\n%s", s)
	}
	for _, tool := range []string{"memory_discussion_write", "memory_discussion_recall", "discussion_subscribe", "reply_to_parent", "memory_handoff"} {
		if !strings.Contains(s, tool) {
			t.Errorf("expected policy to mention %q, got:\n%s", tool, s)
		}
	}
}

func TestWriteSessionGuardrails_CrossSessionPolicy_NotDuplicatedOnSecondWrite(t *testing.T) {
	s := crossSessionStarts(t, GuardrailsOptions{CrossSessionEnabled: true}, GuardrailsOptions{CrossSessionEnabled: true})
	if n := strings.Count(s, "Cross-Session Communication Rule"); n != 1 {
		t.Fatalf("expected exactly 1 occurrence of the policy section, got %d:\n%s", n, s)
	}
}

func TestWriteSessionGuardrails_CrossSessionPolicy_NotAddedWhenDisabled(t *testing.T) {
	s := crossSessionStarts(t, GuardrailsOptions{RTKEnabled: true})
	if strings.Contains(s, "Cross-Session Communication Rule") {
		t.Fatalf("policy should not be injected when CrossSessionEnabled is false, got:\n%s", s)
	}
}

func TestCrossSessionConfig_IsEnabled_DefaultsTrue(t *testing.T) {
	var c config.CrossSessionConfig
	if !c.IsEnabled() {
		t.Error("CrossSessionConfig with nil Enabled should default to true")
	}
	off := false
	c.Enabled = &off
	if c.IsEnabled() {
		t.Error("CrossSessionConfig with Enabled=false should return false")
	}
	on := true
	c.Enabled = &on
	if !c.IsEnabled() {
		t.Error("CrossSessionConfig with Enabled=true should return true")
	}
}
