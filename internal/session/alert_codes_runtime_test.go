package session

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/git"
)

type noticeSink struct{ got []alertspkg.Notice }

func (s *noticeSink) add(n alertspkg.Notice) { s.got = append(s.got, n) }

func (s *noticeSink) only(t *testing.T) alertspkg.Notice {
	t.Helper()
	if len(s.got) != 1 {
		t.Fatalf("notices = %d, want 1", len(s.got))
	}
	return s.got[0]
}

func requireSessionNotice(t *testing.T, n alertspkg.Notice, code string, level alertspkg.Level, args []string, title, body string) {
	t.Helper()
	if n.Code() != code || n.Level() != level || !reflect.DeepEqual(n.Args(), args) {
		t.Fatalf("notice = code %q level %q args %q, want code %q level %q args %q", n.Code(), n.Level(), n.Args(), code, level, args)
	}
	if gt, gb := n.Text(); gt != title || gb != body {
		t.Fatalf("English = %q / %q, want %q / %q", gt, gb, title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimeCanaryAlertCarriesItsCodeAndValues(t *testing.T) {
	mgr, _ := newTestManagerWithFake(t)
	version := "2.1.331"
	mgr.SetClaudeCLIVersionRunner(func(_ context.Context, _ string, _ ...string) ([]byte, error) {
		return []byte(version + " (Claude Code)\n"), nil
	})
	t.Cleanup(func() { mgr.SetClaudeCLIVersionRunner(nil) })
	sink := &noticeSink{}
	mgr.SetPushAlertFn(sink.add)
	mgr.RunClaudeCLICanary()
	restore := canaryFixtureOverride(map[string]string{"claude-2.1.331-startup-idle.txt": "Welcome\n> Try something\n"})
	defer restore()
	version = "2.1.340"
	res := mgr.RunClaudeCLICanary()
	if len(res.Failures) == 0 {
		t.Fatalf("run = %+v, want failures", res)
	}
	n := sink.only(t)
	tool := res.Version
	failures := strings.Join(res.Failures, "; ")
	requireSessionNotice(t, n, "session_claude_cli_screens_changed", alertspkg.LevelWarn, []string{tool, strconv.Itoa(len(res.Failures)), failures},
		"Claude Code "+tool+": recorded screens no longer read as before",
		"The installed Claude Code version text changed to \""+tool+"\" and "+strconv.Itoa(len(res.Failures))+
			" recorded pane capture(s) no longer read the way they were recorded, so prompt-ready and task delivery may misread this version's screen: "+failures+". The agent was not updated or touched.")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimeFilterMatchAlertCarriesItsCodeAndValues(t *testing.T) {
	fs := newFilterStoreT(t)
	if _, err := fs.Add("old-text", FilterActionAlert, "the matched value"); err != nil {
		t.Fatal(err)
	}
	sink := &noticeSink{}
	e := NewFilterEngine(fs, ActionHandlers{AddAlert: func(_ string, n alertspkg.Notice) { sink.add(n) }})
	e.ProcessLine(&Session{ID: "a", FullID: "h-a"}, "old-text")
	requireSessionNotice(t, sink.only(t), "session_filter_match", alertspkg.LevelInfo, []string{"a", "the matched value"},
		"[a] filter match", "the matched value")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimeFinishedWorkerMessageAlertCarriesItsCodeAndValues(t *testing.T) {
	mgr, _, sess, _ := startSignalSession(t, "pi", "do it", &StartOptions{OneShot: true, Name: "the finished worker"})
	sink := &noticeSink{}
	mgr.SetNotDeliveredHook(func(_ string, n alertspkg.Notice) { sink.add(n) })
	writeSignal(t, mgr, sess, "done", time.Second)
	if err := mgr.SendInput(sess.FullID, "MSG-api more work", "api"); err == nil {
		t.Fatal("the send to a finished worker was accepted")
	}
	snap := mgr.store.Snapshot(sess)
	name := snap.Name
	if name == "" {
		name = snap.ID
	}
	n := sink.only(t)
	requireSessionNotice(t, n, "session_message_not_delivered", alertspkg.LevelWarn, []string{name, snap.ID, "api", "MSG-api more work"},
		"Message not delivered: "+name+" has said it is finished",
		"Not delivered to session "+snap.ID+" (via api): \"MSG-api more work\". The one-shot worker has said it is finished and its session is ending. Send it to another session.")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimePushAlertsCarryTheirCodeAndValues(t *testing.T) {
	t.Run("one-shot push fails", func(t *testing.T) {
		_, dir := setupBareClone(t)
		gitRunT(t, dir, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "no-such-remote.git"))
		mgr, fake := newTestManagerWithFake(t)
		sink := &noticeSink{}
		mgr.SetPushAlertFn(sink.add)
		mgr.SetGitPushSettings(func() (string, string) { return "branch", "origin" })
		sess := startFakeOneShot(t, mgr, fake, dir, "create hello.txt", []string{"true"})
		finishOneShot(t, mgr, sess, dir)
		got, _ := mgr.store.Get(sess.FullID)
		reason := strings.TrimPrefix(got.PushWarning, "not pushed: ")
		requireSessionNotice(t, sink.only(t), "session_one_shot_not_pushed", alertspkg.LevelWarn, []string{sess.ID, reason},
			"One-shot "+sess.ID+" not pushed", reason)
	})
	t.Run("teardown push fails", func(t *testing.T) {
		mgr, sess, _ := teardownManager(t, t.TempDir())
		sink := &noticeSink{}
		mgr.SetPushAlertFn(sink.add)
		mgr.recordTeardownPushFailure(sess, "the remote refused it")
		requireSessionNotice(t, sink.only(t), "session_not_pushed_before_teardown", alertspkg.LevelWarn, []string{sess.ID, "the remote refused it"},
			"Session "+sess.ID+" not pushed before teardown", "the remote refused it")
	})
	t.Run("shadow scan finds secrets", func(t *testing.T) {
		mgr, sess, _ := teardownManager(t, t.TempDir())
		sink := &noticeSink{}
		mgr.SetPushAlertFn(sink.add)
		findings := []git.SecretFinding{{Detector: "aws-key", Path: "a.go", Line: 3}, {Detector: "token", Path: "b.go", Line: 9}}
		mgr.recordShadowSecretFindings(sess, "origin", "work", findings)
		summary := git.RedactedFindingsSummary(findings)
		requireSessionNotice(t, sink.only(t), "session_pre_push_secret_findings", alertspkg.LevelWarn, []string{sess.ID, "2", summary},
			"Session "+sess.ID+": 2 pre-push secret finding(s) (shadow mode)", summary)
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimeRTKBlockLeftAlertCarriesItsCodeAndValues(t *testing.T) {
	committed := "# AGENT.md\n\nrules\n"
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENT.md"), []byte(committed+"\n\n"+rtkInstructions()), 0o644); err != nil {
		t.Fatal(err)
	}
	g := &fakeGit{tracked: map[string]bool{}, status: map[string]string{}, head: map[string]string{"AGENT.md": committed}}
	sink := &noticeSink{}
	res := CleanupRTKRulesFiles([]string{dir}, g, sink.add, newCleanupRecord(t))
	if res.Alerts != 1 {
		t.Fatalf("result = %+v", res)
	}
	n := sink.only(t)
	args := n.Args()
	if n.Code() != "session_rtk_block_left" || n.Level() != alertspkg.LevelWarn || len(args) != 3 || args[0] != "AGENT.md" || args[1] != dir || !strings.HasPrefix(args[2], "AGENT.md: ") {
		t.Fatalf("notice = code %q level %q args %q", n.Code(), n.Level(), args)
	}
	title, body := n.Text()
	if title != "Datawatch block left in AGENT.md" ||
		body != dir+" still contains an old datawatch block (RTK, cross-session or memory instructions) that datawatch no longer writes. It was not removed automatically because removal is not provably lossless — "+args[2]+". Remove the block by hand if you do not want it." {
		t.Fatalf("English = %q / %q", title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimeStartupDialogAlertCarriesItsCodeAndValues(t *testing.T) {
	mgr, f := newTestManagerWithFake(t)
	held := addNamedHolder(t, mgr, f, "aa01", "worker", StateRunning, idlePane)
	sink := &noticeSink{}
	mgr.SetSessionNoticeHook(sink.add)
	mgr.ReportStartupDialogLeft(held.FullID, "start-up dialog still up after 2 answers; answer it yourself")
	requireSessionNotice(t, sink.only(t), "session_startup_dialog_left", alertspkg.LevelWarn,
		[]string{"start-up dialog still up after 2 answers; answer it yourself", "worker [aa01]"},
		"start-up dialog still up after 2 answers; answer it yourself", "session worker [aa01]")
}
