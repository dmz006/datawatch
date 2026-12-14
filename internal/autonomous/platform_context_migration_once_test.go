package autonomous

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const onceRules = "# Rules\n\nuser line\n"

func onceReload(t *testing.T, h *pcHarness, dir string) *pcHarness {
	t.Helper()
	m, err := NewManager(dir, DefaultConfig(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	m.SetAuditFn(h.m.auditFn)
	return &pcHarness{m: m}
}

func onceHarness(t *testing.T) (*pcHarness, string) {
	t.Helper()
	dir := t.TempDir()
	m, err := NewManager(dir, DefaultConfig(), nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h := &pcHarness{m: m}
	m.SetAuditFn(func(a string, d map[string]any) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.actions = append(h.actions, a)
		h.details = append(h.details, d)
	})
	return h, dir
}

// Source: docs/datawatch-definitions.md, the platform context block is removed from a rules file once.
func TestCleanupOncePlatformContextBlockIsNotRemovedTwice(t *testing.T) {
	h, data := onceHarness(t)
	project := t.TempDir()
	agent := filepath.Join(project, "AGENT.md")
	pcWriteFile(t, agent, onceRules+"\n"+pcBlock())
	h.addAutomation(t, "once", project)

	h.m.sweepPlatformContextMigration()
	if got := pcReadFile(t, agent); got != onceRules {
		t.Fatalf("first pass left %q", got)
	}
	back := onceRules + "\n" + pcBlock()
	pcWriteFile(t, agent, back)
	h.m.sweepPlatformContextMigration()
	reloaded := onceReload(t, h, data)
	reloaded.m.sweepPlatformContextMigration()

	if got := pcReadFile(t, filepath.Join(data, "autonomous", "platform_context_cleanup.json")); !strings.Contains(got, "blocks_removed") {
		t.Errorf("record = %s, want the file recorded as blocks_removed", got)
	}
	if got := pcReadFile(t, agent); got != back {
		t.Errorf("a finished file was cleaned again: %q", got)
	}
	if got := len(h.actionsFor(platformContextMigratedAction)); got != 1 {
		t.Errorf("recorded %d events, want 1", got)
	}
}

// Source: docs/datawatch-definitions.md, a missing or unreadable rules file is not recorded and is tried again.
func TestCleanupOnceMissingRulesFileIsHandledWhenItAppears(t *testing.T) {
	h, _ := onceHarness(t)
	project := t.TempDir()
	agent := filepath.Join(project, "AGENT.md")
	claude := filepath.Join(project, "CLAUDE.md")
	if err := os.Mkdir(claude, 0o755); err != nil {
		t.Fatal(err)
	}
	h.addAutomation(t, "later", project)
	h.m.sweepPlatformContextMigration()

	if err := os.Remove(claude); err != nil {
		t.Fatal(err)
	}
	pcWriteFile(t, agent, onceRules+"\n"+pcBlock())
	pcWriteFile(t, claude, onceRules+"\n"+pcBlock())
	h.m.sweepPlatformContextMigration()

	for _, f := range []string{agent, claude} {
		if got := pcReadFile(t, f); got != onceRules {
			t.Errorf("%s not cleaned once it could be read: %q", filepath.Base(f), got)
		}
	}
}

// Source: docs/datawatch-definitions.md, a file with no block is finished too.
func TestCleanupOnceFileWithoutABlockIsFinished(t *testing.T) {
	h, _ := onceHarness(t)
	project := t.TempDir()
	agent := filepath.Join(project, "AGENT.md")
	pcWriteFile(t, agent, onceRules)
	h.addAutomation(t, "clean", project)
	h.m.sweepPlatformContextMigration()

	later := onceRules + "\n" + pcBlock()
	pcWriteFile(t, agent, later)
	h.m.sweepPlatformContextMigration()
	if got := pcReadFile(t, agent); got != later {
		t.Errorf("a finished file was cleaned: %q", got)
	}
}

// Source: docs/datawatch-definitions.md, a record that cannot be read changes nothing.
func TestCleanupOnceUnreadableRecordLeavesRulesFiles(t *testing.T) {
	h, data := onceHarness(t)
	project := t.TempDir()
	agent := filepath.Join(project, "AGENT.md")
	with := onceRules + "\n" + pcBlock()
	pcWriteFile(t, agent, with)
	h.addAutomation(t, "damaged", project)
	pcWriteFile(t, filepath.Join(data, "autonomous", "platform_context_cleanup.json"), "{not json")

	h.m.sweepPlatformContextMigration()

	if got := pcReadFile(t, agent); got != with {
		t.Errorf("changed with an unreadable record: %q", got)
	}
}
