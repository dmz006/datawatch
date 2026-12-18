package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/secfile"
)

// Source: operator decision 2026-12-13, datawatch writes no session text into a project's AGENT.md or CLAUDE.md.
func TestRemovedRulesWriteSessionStartLeavesRulesFiles(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	yaml := "data_dir: " + t.TempDir() + "\nrtk:\n  enabled: true\n  write_rules_files: true\n"
	if err := os.WriteFile(cfgPath, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	dir := pcGitRepo(t)
	before := map[string]string{}
	for _, f := range []string{"AGENT.md", "CLAUDE.md"} {
		before[f] = staleHeaderRules(f)
		if err := os.WriteFile(filepath.Join(dir, f), []byte(before[f]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pcCommit(t, dir)

	mgr, fake := newTestManagerWithFake(t)
	mgr.SetConfig(cfg)
	opts := &StartOptions{LaunchFn: func(_ context.Context, _, tmuxSession, _, _ string) error {
		return fake.NewSessionWithSize(tmuxSession, 80, 24)
	}}
	if _, err := mgr.Start(context.Background(), "a task", "", dir, opts); err != nil {
		t.Fatal(err)
	}

	for f, want := range before {
		if got := pcRead(t, filepath.Join(dir, f)); got != want {
			t.Errorf("%s changed at session start:\n%s", f, got)
		}
	}
	if local := pcRead(t, filepath.Join(dir, "CLAUDE.local.md")); !strings.Contains(local, rtkInstructions()) {
		t.Errorf("CLAUDE.local.md lacks the RTK text:\n%s", local)
	}
}

const onceRulesText = "# AGENT.md\n\nrules\n"

func onceRepo(t *testing.T) (dir, agent string) {
	t.Helper()
	dir = pcGitRepo(t)
	agent = filepath.Join(dir, "AGENT.md")
	writeRules(t, agent, onceRulesText)
	pcCommit(t, dir)
	return dir, agent
}

func writeRules(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func onceManager(t *testing.T, data, project string, alerts *int, key ...[]byte) *Manager {
	t.Helper()
	m, err := NewManager("host", data, "", 0, key...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	m.SetPushAlertFn(func(alertspkg.Notice) { *alerts++ })
	if err := m.store.Save(&Session{ID: "ab12", FullID: "host-ab12", ProjectDir: project}); err != nil {
		t.Fatal(err)
	}
	return m
}

// Source: docs/rtk-integration.md, old blocks are removed once per file.
func TestCleanupOnceOldBlockIsNotRemovedTwice(t *testing.T) {
	dir, agent := onceRepo(t)
	data, alerts := t.TempDir(), 0
	old := onceRulesText + "\n\n" + rtkInstructions()
	writeRules(t, agent, old)

	res := onceManager(t, data, dir, &alerts).CleanupRTKRulesFiles()
	if len(res.Cleaned) != 1 || pcRead(t, agent) != onceRulesText {
		t.Fatalf("first pass: %+v, file %q", res, pcRead(t, agent))
	}
	record := pcRead(t, filepath.Join(data, "rules_cleanup.json"))
	if !strings.Contains(record, agent) || !strings.Contains(record, "blocks_removed") {
		t.Errorf("record = %s", record)
	}

	writeRules(t, agent, old)
	res = onceManager(t, data, dir, &alerts).CleanupRTKRulesFiles()
	if len(res.Cleaned) != 0 || pcRead(t, agent) != old || alerts != 0 {
		t.Errorf("second pass by a new manager: %+v, alerts %d", res, alerts)
	}
}

// Source: docs/rtk-integration.md, a file left alone as unsafe raises its alert once.
func TestCleanupOnceUnsafeFileAlertsOnce(t *testing.T) {
	dir, agent := onceRepo(t)
	data, alerts := t.TempDir(), 0
	edited := onceRulesText + "\n\n" + rtkInstructions() + "\nan operator edit\n"
	writeRules(t, agent, edited)

	onceManager(t, data, dir, &alerts).CleanupRTKRulesFiles()
	onceManager(t, data, dir, &alerts).CleanupRTKRulesFiles()

	if alerts != 1 || pcRead(t, agent) != edited {
		t.Errorf("alerts = %d over two passes, want 1 with the file unchanged", alerts)
	}
	record := pcRead(t, filepath.Join(data, "rules_cleanup.json"))
	if !strings.Contains(record, agent) || !strings.Contains(record, "left_unsafe") {
		t.Errorf("record = %s, want the unsafe file recorded as left_unsafe", record)
	}
}

// Source: docs/rtk-integration.md, an untracked file with no RTK block is finished without an alert.
func TestCleanupOnceUntrackedFileWithoutRTKIsFinished(t *testing.T) {
	dir, _ := onceRepo(t)
	untracked := filepath.Join(dir, "CLAUDE.md")
	data, alerts := t.TempDir(), 0
	writeRules(t, untracked, onceRulesText+"\n\n"+memoryInstructions())

	onceManager(t, data, dir, &alerts).CleanupRTKRulesFiles()

	record := pcRead(t, filepath.Join(data, "rules_cleanup.json"))
	if !strings.Contains(record, untracked) || !strings.Contains(record, "nothing_to_remove") {
		t.Errorf("record = %s, want the untracked file finished as nothing_to_remove", record)
	}
	if alerts != 0 || pcRead(t, untracked) != onceRulesText+"\n\n"+memoryInstructions() {
		t.Errorf("alerts = %d; want no alert and the file unchanged", alerts)
	}
}

// Source: docs/rtk-integration.md, a git error is not recorded and the file is tried again.
func TestCleanupOnceGitErrorIsTriedAgain(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	agent := filepath.Join(dir, "AGENT.md")
	old := onceRulesText + "\n\n" + rtkInstructions()
	writeRules(t, agent, old)
	claude := filepath.Join(dir, "CLAUDE.md")
	quiet := onceRulesText + "\n\n" + crossSessionCommunicationRule()
	writeRules(t, claude, quiet)
	data, alerts := t.TempDir(), 0

	onceManager(t, data, dir, &alerts).CleanupRTKRulesFiles()
	if raw, err := os.ReadFile(filepath.Join(data, "rules_cleanup.json")); err == nil && strings.Contains(string(raw), dir) {
		t.Fatalf("a git error was recorded: %s", raw)
	}

	writeRules(t, agent, onceRulesText)
	writeRules(t, claude, onceRulesText)
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "t"}} {
		untrackedGit(t, dir, args...)
	}
	pcCommit(t, dir)
	writeRules(t, agent, old)
	writeRules(t, claude, quiet)
	res := onceManager(t, data, dir, &alerts).CleanupRTKRulesFiles()
	if len(res.Cleaned) != 2 || pcRead(t, agent) != onceRulesText || pcRead(t, claude) != onceRulesText {
		t.Errorf("not cleaned once git answered: %+v", res)
	}
}

// Source: docs/rtk-integration.md, a record that cannot be read changes nothing.
func TestCleanupOnceUnreadableRecordChangesNothing(t *testing.T) {
	dir, agent := onceRepo(t)
	data, alerts := t.TempDir(), 0
	old := onceRulesText + "\n\n" + rtkInstructions()
	writeRules(t, agent, old)
	writeRules(t, filepath.Join(data, "rules_cleanup.json"), "{not json")

	res := onceManager(t, data, dir, &alerts).CleanupRTKRulesFiles()

	if len(res.Cleaned) != 0 || pcRead(t, agent) != old || alerts != 0 {
		t.Errorf("changed with an unreadable record: %+v, alerts %d", res, alerts)
	}
}

// Source: docs/rtk-integration.md, the record is encrypted like the session store beside it.
func TestCleanupOnceRecordSealedWithTheStoreKey(t *testing.T) {
	dir, agent := onceRepo(t)
	data, alerts := t.TempDir(), 0
	writeRules(t, agent, onceRulesText+"\n\n"+rtkInstructions())

	onceManager(t, data, dir, &alerts, make([]byte, 32)).CleanupRTKRulesFiles()

	raw, err := os.ReadFile(filepath.Join(data, "rules_cleanup.json"))
	if err != nil || !secfile.IsEncrypted(raw) {
		t.Errorf("record missing or in the clear (%v)", err)
	}
}

// Source: docs/rtk-integration.md, a file with no block is finished and a missing one is not.
func TestCleanupOnceBlocklessFileIsFinishedMissingOneIsNot(t *testing.T) {
	dir, agent := onceRepo(t)
	claude := filepath.Join(dir, "CLAUDE.md")
	data, alerts := t.TempDir(), 0
	onceManager(t, data, dir, &alerts).CleanupRTKRulesFiles()

	writeRules(t, claude, onceRulesText)
	pcCommit(t, dir)
	old := onceRulesText + "\n\n" + rtkInstructions()
	writeRules(t, agent, old)
	writeRules(t, claude, old)
	onceManager(t, data, dir, &alerts).CleanupRTKRulesFiles()

	if pcRead(t, agent) != old {
		t.Error("a file finished with no block was cleaned later")
	}
	if pcRead(t, claude) != onceRulesText {
		t.Error("a file that did not exist on the first pass was not cleaned")
	}
}

// Source: docs/rtk-integration.md, a write error is not recorded and the file is tried again.
func TestCleanupOnceFailedWriteIsTriedAgain(t *testing.T) {
	dir, agent := onceRepo(t)
	data, alerts := t.TempDir(), 0
	writeRules(t, agent, onceRulesText+"\n\n"+rtkInstructions())
	if err := os.Chmod(agent, 0o444); err != nil {
		t.Fatal(err)
	}
	onceManager(t, data, dir, &alerts).CleanupRTKRulesFiles()
	if pcRead(t, agent) == onceRulesText {
		t.Fatal("the first pass could write a read-only file, so this proves nothing")
	}
	if err := os.Chmod(agent, 0o644); err != nil {
		t.Fatal(err)
	}
	onceManager(t, data, dir, &alerts).CleanupRTKRulesFiles()
	if pcRead(t, agent) != onceRulesText {
		t.Error("not cleaned once the file could be written")
	}
}

type failingGit struct {
	fakeGit
	fail string
}

func (f *failingGit) Git(dir string, args ...string) (string, error) {
	if args[0] == f.fail {
		return "", errors.New("exit status 128")
	}
	return f.fakeGit.Git(dir, args...)
}

// Source: docs/rtk-integration.md, a git error at any step is not recorded.
func TestCleanupOnceNoGitStepFailureIsRecorded(t *testing.T) {
	for _, step := range []string{"ls-files", "status", "show"} {
		dir := t.TempDir()
		agent := filepath.Join(dir, "AGENT.md")
		writeRules(t, agent, onceRulesText+"\n\n"+rtkInstructions())
		record := newCleanupRecord(t)
		git := &failingGit{fail: step, fakeGit: fakeGit{
			tracked: map[string]bool{"AGENT.md": true},
			status:  map[string]string{"AGENT.md": " M AGENT.md\n"},
			head:    map[string]string{"AGENT.md": onceRulesText},
		}}
		CleanupRTKRulesFiles([]string{dir}, git, nil, record)
		if record.Finished(agent) {
			t.Errorf("a %s failure was recorded", step)
		}
		git.fail = ""
		if res := CleanupRTKRulesFiles([]string{dir}, git, nil, record); len(res.Cleaned) != 1 {
			t.Errorf("after a %s failure the file was not tried again: %+v", step, res)
		}
	}
}
