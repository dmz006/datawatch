package autonomous

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/session"
)

const (
	siteIDs        = "Automaton: p1 (Plan)\nTask: t1 (Task)\n"
	siteCapKeep    = "Nothing starts the task again until you force-reset it, which clears the count. Answer the operator question for the task, or cancel it."
	siteReviewEnd  = "Ways to act: retry the task, change its spec, change its worker, narrow its scope to fewer files, or cancel it."
	siteNoRetryEnd = "Ways to act: change the task so it can be verified (give it files to write, a verification script, or a changeable spec), or cancel it."
	siteLostTail   = "Read the session's output and the project's changes, then: datawatch autonomous resolve-review "
)

func requireSiteNotice(t *testing.T, n alerts.Notice, code *alerts.Code, level alerts.Level, args []string, title, body string) {
	t.Helper()
	if n.Code() != code.Name() || n.Level() != level || !reflect.DeepEqual(n.Args(), args) {
		t.Fatalf("notice = code %q level %q args %q, want code %q level %q args %q", n.Code(), n.Level(), n.Args(), code.Name(), level, args)
	}
	if gt, gb := n.Text(); gt != title || gb != body {
		t.Fatalf("Text() = %q, %q\nwant      %q, %q", gt, gb, title, body)
	}
}

func onlyNotice(t *testing.T, c *noticeCatcher) alerts.Notice {
	t.Helper()
	got := c.take()
	if len(got) != 1 {
		t.Fatalf("sink took %d notices, want 1", len(got))
	}
	return got[0]
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesHoldsTaskAlertsCarryTheirCodeAndValues(t *testing.T) {
	prd := &PRD{ID: "p1", Title: "Plan"}
	task := &Task{ID: "t1", Title: "Task"}
	last := &TaskAttempt{Backend: "claude", Model: "sonnet"}
	m, c := levelFixture(t)
	_, maxTotal := m.attemptCapConfig(prd)
	cases := []struct {
		name  string
		raise func()
		code  *alerts.Code
		level alerts.Level
		args  []string
		title string
		body  string
	}{
		{"attempt cap without a worker", func() { m.raiseAttemptCapAlert(prd, task, 5, 4, nil) }, alerts.CodeAutomatonTaskAttemptCapNoWorker, alerts.LevelError,
			[]string{"p1", "Plan", "t1", "Task", "5", "4"}, "Automaton task reached its attempt cap",
			siteIDs + "Attempts started: 5 of 4\nLast worker: none recorded\n" + siteCapKeep},
		{"attempt cap with a worker", func() { m.raiseAttemptCapAlert(prd, task, 5, 4, last) }, alerts.CodeAutomatonTaskAttemptCap, alerts.LevelError,
			[]string{"p1", "Plan", "t1", "Task", "5", "4", "claude/sonnet"}, "Automaton task reached its attempt cap",
			siteIDs + "Attempts started: 5 of 4\nLast worker: claude/sonnet\n" + siteCapKeep},
		{"attempt cap seed", func() { m.raiseAttemptCapSeedAlert(prd, []seedHeldTask{{id: "t1", title: "Task", total: 5}}) }, alerts.CodeAutomatonTasksHeldAtAttemptCap, alerts.LevelError,
			[]string{"p1", "Plan", "1", strconv.Itoa(maxTotal), "Task (t1, 5 attempts)"}, "Automaton tasks held at the attempt cap",
			"Automaton: p1 (Plan)\nTasks held: 1 (attempt cap " + strconv.Itoa(maxTotal) + "): Task (t1, 5 attempts)\nThese tasks ran before the cap existed and their history already shows more attempts than the cap allows. Nothing starts them again until you answer the operator question for the Automaton, or force-reset a task."},
		{"decision hold", func() { m.raiseDecisionHoldAlert(prd, task, "question q-1") }, alerts.CodeAutomatonTaskWaitingForDecision, alerts.LevelWarn,
			[]string{"p1", "Plan", "t1", "Task", "question q-1"}, "Automaton task waiting for a decision",
			siteIDs + "Waiting on: question q-1\nThe task starts by itself once the decision is answered."},
		{"review alert without a worker", func() { m.raiseReviewAlert(prd, task, 3, nil) }, alerts.CodeAutomatonTaskNeedsReviewNoWorker, alerts.LevelError,
			[]string{"p1", "Plan", "t1", "Task", "3"}, "Automaton task needs review",
			siteIDs + "Failed attempts: 3\nLast worker: none recorded\n" + siteReviewEnd},
		{"review alert with a worker", func() { m.raiseReviewAlert(prd, task, 3, last) }, alerts.CodeAutomatonTaskNeedsReview, alerts.LevelError,
			[]string{"p1", "Plan", "t1", "Task", "3", "claude/sonnet"}, "Automaton task needs review",
			siteIDs + "Failed attempts: 3\nLast worker: claude/sonnet\n" + siteReviewEnd},
		{"no retry without a worker", func() { m.raiseNoRetryAlert(prd, task, "nothing to verify", nil) }, alerts.CodeAutomatonTaskNoRetryNoWorker, alerts.LevelError,
			[]string{"p1", "Plan", "t1", "Task", "nothing to verify"}, "Automaton task needs review (no retry)",
			siteIDs + "No retry — nothing to verify\nLast worker: none recorded\n" + siteNoRetryEnd},
		{"no retry with a worker", func() { m.raiseNoRetryAlert(prd, task, "nothing to verify", last) }, alerts.CodeAutomatonTaskNoRetry, alerts.LevelError,
			[]string{"p1", "Plan", "t1", "Task", "nothing to verify", "claude/sonnet"}, "Automaton task needs review (no retry)",
			siteIDs + "No retry — nothing to verify\nLast worker: claude/sonnet\n" + siteNoRetryEnd},
		{"infra hold", func() { m.raiseInfraHoldAlert(prd, task, "spawn_error", "no disk", 3) }, alerts.CodeAutomatonTaskInfraRetryHold, alerts.LevelError,
			[]string{"p1", "Plan", "t1", "Task", "spawn_error", "no disk", "3"}, "Automaton task held after infrastructure retries",
			siteIDs + "Infrastructure failure: spawn_error\nCause: no disk\nInfrastructure retries used: 3\nWays to act: retry the task now, which starts it with a fresh set of retries, or cancel it. Answer the operator question for the task, or resolve the task review."},
		{"verifier fault", func() { m.raiseVerifierFaultAlert(prd, task, "no verdict", 2) }, alerts.CodeAutomatonTaskVerifierNoVerdict, alerts.LevelError,
			[]string{"p1", "Plan", "t1", "Task", "no verdict", "2"}, "Automaton task held: no verdict from the verifier",
			siteIDs + "Cause: no verdict\nVerifier-only retries used: 2\nThe worker's commit is kept and was never judged. Ways to act: accept the result after checking it, retry the task (this runs the worker again), or cancel it."},
		{"worktree integrity", func() { m.raiseWorktreeIntegrityAlert(prd, task, "/work/p1", "not a git worktree") }, alerts.CodeAutomatonProjectDirNotWorktree, alerts.LevelError,
			[]string{"p1", "Plan", "t1", "Task", "/work/p1", "not a git worktree"}, "Automaton project directory is not a worktree",
			siteIDs + "Project directory: /work/p1\nFailed check: not a git worktree\nWays to act: repair the directory, for example by re-adding it with git worktree add, and run the Automaton again."},
		{"hold expired", func() { m.alertHoldExpired(prd, "waiting for a review") }, alerts.CodeAutomatonHoldExpired, alerts.LevelWarn,
			[]string{"Plan", "waiting for a review"}, "Automaton hold expired",
			"Automaton \"Plan\" was on hold (reason: waiting for a review); its hold-until time has passed. The Automaton stays held and is ready to review: release the hold, or give it a new hold-until time."},
		{"hold expired without a title", func() { m.alertHoldExpired(&PRD{ID: "p2"}, "away") }, alerts.CodeAutomatonHoldExpired, alerts.LevelWarn,
			[]string{"p2", "away"}, "Automaton hold expired",
			"Automaton \"p2\" was on hold (reason: away); its hold-until time has passed. The Automaton stays held and is ready to review: release the hold, or give it a new hold-until time."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c.mu.Lock()
			c.got = nil
			c.mu.Unlock()
			tc.raise()
			requireSiteNotice(t, onlyNotice(t, c), tc.code, tc.level, tc.args, tc.title, tc.body)
		})
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesHoldsStartPlanningAndBootAlerts(t *testing.T) {
	t.Run("start problem", func(t *testing.T) {
		m, c := levelFixture(t)
		prd, err := m.store.CreatePRD("spec", "/p", "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		m.noteStartProblem(prd.ID, "run_failed", "no worker")
		requireSiteNotice(t, onlyNotice(t, c), alerts.CodeAutomatonNotRunning, alerts.LevelWarn,
			[]string{prd.ID, "no worker"}, "Automaton not running", "Automaton "+prd.ID+": no worker")
	})
	t.Run("planning kept failing", func(t *testing.T) {
		m, c := levelFixture(t)
		prd, err := m.store.CreatePRD("spec", "/p", "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		_ = m.holdForPlanningLoop(prd, 3)
		requireSiteNotice(t, onlyNotice(t, c), alerts.CodeAutomatonPlanningHeld, alerts.LevelError,
			[]string{prd.ID, prd.Title, "3"}, "Automaton held: planning kept failing",
			"Automaton: "+prd.ID+" ("+prd.Title+")\nthe engine started planning 3 times without an accepted plan; plan it by hand, or release the hold to let the engine try again.")
	})
	for _, tc := range []struct {
		name    string
		prior   PRDStatus
		code    *alerts.Code
		wasText string
	}{
		{"parked at boot resume after running", PRDRunning, alerts.CodeAutomatonBootResumeParked, "left running"},
		{"parked at boot resume after failing", PRDFailed, alerts.CodeAutomatonBootResumeParkedFailed, "left running or failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := cmFixture(t)
			var got []alerts.Notice
			m.SetAlertFn(func(n alerts.Notice) { got = append(got, n) })
			prd, err := m.store.CreatePRD("spec", "/p", "", "", "")
			if err != nil {
				t.Fatal(err)
			}
			if err := m.parkPRDForBootResume(prd, tc.prior, "it was running"); err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 {
				t.Fatalf("alertFn took %d notices, want 1", len(got))
			}
			requireSiteNotice(t, got[0], tc.code, alerts.LevelWarn, []string{prd.ID, prd.Title, "it was running"}, "Automaton parked at boot resume",
				"Automaton "+prd.ID+" \""+prd.Title+"\" was "+tc.wasText+" before the daemon restarted and did not auto-resume. Reason: it was running. To run it again, resume it with the resume action (REST POST on the automaton resume endpoint, MCP autonomous_prd_resume, CLI, chat command or the PWA Resume button).")
		})
	}
	t.Run("planning could not be planned", func(t *testing.T) {
		f := newPFFixture(t, "Plan with a bad path /usr/local/bin/tool here.")
		c := &noticeCatcher{}
		f.m.SetAlertSink(c.sink)
		f.m.store.WithLock(func() {
			f.prd.LastDecomposeFailure = &FailureReason{Category: "scope", Source: "no-abs-paths", Detail: "boom"}
		})
		f.m.onPlanningFailureTerminal(f.prd)
		requireSiteNotice(t, onlyNotice(t, c), alerts.CodeAutomatonPlanningFailed, alerts.LevelWarn,
			[]string{f.prd.ID, "scope", "no-abs-paths", "boom"}, "Automaton could not be planned: "+f.prd.ID, "Planning failed (scope, rule no-abs-paths): boom")
	})
	t.Run("planning could not be planned with phrases", func(t *testing.T) {
		f := newPFFixture(t, "Plan with a bad path /usr/local/bin/tool here.")
		c := &noticeCatcher{}
		f.m.SetAlertSink(c.sink)
		f.m.store.WithLock(func() {
			f.prd.Title = "Tool"
			f.prd.LastDecomposeFailure = &FailureReason{Category: "scope", Source: "no-abs-paths", Detail: "boom", Phrases: []string{"/usr/bin/x", "/opt/y"}}
		})
		f.m.onPlanningFailureTerminal(f.prd)
		requireSiteNotice(t, onlyNotice(t, c), alerts.CodeAutomatonPlanningFailedPhrases, alerts.LevelWarn,
			[]string{"Tool", "scope", "no-abs-paths", "boom", "/usr/bin/x; /opt/y"}, "Automaton could not be planned: Tool",
			"Planning failed (scope, rule no-abs-paths): boom\nPhrases: /usr/bin/x; /opt/y")
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesHoldsLostWorkerAlerts(t *testing.T) {
	run := func(t *testing.T, lost func(string) (bool, error)) (alerts.Notice, *PRD) {
		t.Helper()
		m, prd, _ := downPRD(t, TaskVerifying, false, map[string]string{"sess-w": "worker tick 1\n"})
		c := &noticeCatcher{}
		m.SetAlertSink(c.sink)
		m.SetSessionLostFn(lost)
		bootPasses["reconcile"](m, prd)
		return onlyNotice(t, c), prd
	}
	t.Run("terminal lost", func(t *testing.T) {
		n, prd := run(t, func(id string) (bool, error) { return false, WorkerTerminalLostError(id) })
		task := prd.Story[0].Tasks[0]
		requireSiteNotice(t, n, alerts.CodeAutomatonTaskTerminalLost, alerts.LevelError,
			[]string{prd.ID, prd.Title, task.ID, task.Title, "sess-w"}, "Automaton task paused: its worker lost its terminal",
			"Automaton: "+prd.ID+" ("+prd.Title+")\nTask: "+task.ID+" ("+task.Title+")\nThe task is not verified, completed or run again: the worker's terminal was lost before it reported a result (session sess-w); running it again could repeat what it already did.\n"+
				siteLostTail+prd.ID+" --task "+task.ID+" --action retry|cancel")
	})
	t.Run("restart cut off with records", func(t *testing.T) {
		n, prd := run(t, restartCutOff)
		task := prd.Story[0].Tasks[0]
		requireSiteNotice(t, n, alerts.CodeAutomatonTaskRestartCutOff, alerts.LevelError,
			[]string{prd.ID, prd.Title, task.ID, task.Title, "sess-w", cutRecords}, "Automaton task paused: its worker lost its terminal",
			"Automaton: "+prd.ID+" ("+prd.Title+")\nTask: "+task.ID+" ("+task.Title+")\nThe task is not verified, completed or run again: the worker's terminal was lost in a restart before it reported a result (session sess-w); running it again could repeat what it already did.\nWhat datawatch recorded: "+cutRecords+".\n"+
				siteLostTail+prd.ID+" --task "+task.ID+" --action accept (it already happened: mark it done) | retry (run it again) | cancel")
	})
	t.Run("restart cut off without records", func(t *testing.T) {
		n, prd := run(t, func(id string) (bool, error) { return false, &RestartCutOff{SessionID: id} })
		task := prd.Story[0].Tasks[0]
		requireSiteNotice(t, n, alerts.CodeAutomatonTaskRestartCutOffNoRecords, alerts.LevelError,
			[]string{prd.ID, prd.Title, task.ID, task.Title, "sess-w"}, "Automaton task paused: its worker lost its terminal",
			"Automaton: "+prd.ID+" ("+prd.Title+")\nTask: "+task.ID+" ("+task.Title+")\nThe task is not verified, completed or run again: the worker's terminal was lost in a restart before it reported a result (session sess-w); running it again could repeat what it already did.\n"+
				siteLostTail+prd.ID+" --task "+task.ID+" --action accept (it already happened: mark it done) | retry (run it again) | cancel")
	})
	t.Run("run again", func(t *testing.T) {
		lerr := LaunchFailureErrorWithReason("sess-w", "claude-code", "failed", "nothing was typed, so nothing was done")
		n, prd := run(t, func(string) (bool, error) { return false, lerr })
		task := prd.Story[0].Tasks[0]
		requireSiteNotice(t, n, alerts.CodeAutomatonTaskRunAgain, alerts.LevelWarn,
			[]string{prd.ID, prd.Title, task.ID, task.Title, lerr.Error()}, "Automaton task run again: its worker was cut off before it did anything",
			"Automaton: "+prd.ID+" ("+prd.Title+")\nTask: "+task.ID+" ("+task.Title+")\nIt is run again as a fresh run: "+lerr.Error()+".")
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesHoldsUndeclaredEditAndUIPrompt(t *testing.T) {
	t.Run("undeclared edit", func(t *testing.T) {
		m, prd, task, dir, _, _ := undeclaredFixture(t, "warn", []string{"a.go"})
		c := &noticeCatcher{}
		m.SetAlertSink(c.sink)
		workerCommit(t, dir)
		m.checkUndeclaredEdits(context.Background(), prd, task)
		requireSiteNotice(t, onlyNotice(t, c), alerts.CodeUndeclaredEditDetected, alerts.LevelWarn,
			[]string{prd.ID, "task-1", "b.go"}, "Undeclared edit detected", "prd "+prd.ID+" task task-1: b.go")
	})
	t.Run("ui prompt with a cursor and dismiss keys", func(t *testing.T) {
		var got []alerts.Notice
		d := UIPromptEscalationDeps{FallbackAlert: func(_ string, n alerts.Notice) { got = append(got, n) }}
		d.fallback(session.UIPromptEscalateEvent{SessionFullID: "host-s1", Backend: "claude", Task: "t1", PromptKind: "trust",
			SelectedOption: "Yes", SettingEnabled: true, DismissAttempts: 2}, "the question channel is off")
		if len(got) != 1 {
			t.Fatalf("notices = %d, want 1", len(got))
		}
		requireSiteNotice(t, got[0], alerts.CodeSessionUIPromptBlocked, alerts.LevelError,
			[]string{"host-s1", "claude", "t1", "trust", " (cursor on Yes)", "2 dismiss key(s) were sent and the prompt is still on screen", "the question channel is off"},
			"Session host-s1 is blocked on a UI prompt and needs operator attention",
			"Automaton escalation: session host-s1 (backend claude, task t1) is parked on an interstitial UI prompt of kind \"trust\" (cursor on Yes).\nWhat the daemon did: 2 dismiss key(s) were sent and the prompt is still on screen\nAnswer the prompt in the session's pane; the daemon will not press any key on it.\n(The question channel could not carry this escalation: the question channel is off.)")
	})
	t.Run("ui prompt without a cursor and dismissing off", func(t *testing.T) {
		var got []alerts.Notice
		d := UIPromptEscalationDeps{FallbackAlert: func(_ string, n alerts.Notice) { got = append(got, n) }}
		d.fallback(session.UIPromptEscalateEvent{SessionFullID: "host-s1", Backend: "claude", Task: "t1", PromptKind: "trust"}, "raising failed")
		if len(got) != 1 {
			t.Fatalf("notices = %d, want 1", len(got))
		}
		requireSiteNotice(t, got[0], alerts.CodeSessionUIPromptBlocked, alerts.LevelError,
			[]string{"host-s1", "claude", "t1", "trust", "", "none — session.dismiss_ui_prompts is off, so no dismiss key was ever sent", "raising failed"},
			"Session host-s1 is blocked on a UI prompt and needs operator attention",
			"Automaton escalation: session host-s1 (backend claude, task t1) is parked on an interstitial UI prompt of kind \"trust\".\nWhat the daemon did: none — session.dismiss_ui_prompts is off, so no dismiss key was ever sent\nAnswer the prompt in the session's pane; the daemon will not press any key on it.\n(The question channel could not carry this escalation: raising failed.)")
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesHoldsProtectedPathsAlerts(t *testing.T) {
	rig := func(t *testing.T) (*uncommittedHoldRig, *noticeCatcher, []string, string) {
		r := newUncommittedHoldRig(t, true)
		c := &noticeCatcher{}
		r.m.SetAlertSink(c.sink)
		return r, c, []string{r.prd.ID, "Dogfood Automaton", r.task.ID, "Task 1"}, ""
	}
	t.Run("held warned and blocked", func(t *testing.T) {
		for _, tc := range []struct {
			title string
			code  *alerts.Code
			raise func(r *uncommittedHoldRig)
		}{
			{"Protected paths held", alerts.CodeProtectedPathsHeld, func(r *uncommittedHoldRig) {
				_ = r.m.holdForProtectedPaths(r.prd, r.task, protectedHoldPaths(), "abc123")
			}},
			{"Protected paths warning", alerts.CodeProtectedPathsWarning, func(r *uncommittedHoldRig) { r.m.warnProtectedPaths(r.prd, r.task, protectedHoldPaths(), "abc123") }},
			{"Protected paths blocked", alerts.CodeProtectedPathsBlocked, func(r *uncommittedHoldRig) {
				_ = r.m.blockProtectedPaths(r.prd, r.task, protectedHoldPaths(), "abc123")
			}},
		} {
			r, c, ids, _ := rig(t)
			tc.raise(r)
			files := ".github/workflows/ci.yml, AGENT.md, internal/autonomous/rules.go"
			requireSiteNotice(t, onlyNotice(t, c), tc.code, alerts.LevelWarn, append(ids, files), tc.title,
				"Automaton "+r.prd.ID+" (Dogfood Automaton), task "+r.task.ID+" (Task 1): the commit changed protected paths: "+files)
		}
	})
	t.Run("check skipped", func(t *testing.T) {
		r, c, ids, _ := rig(t)
		r.m.recordProtectedPathsCheckSkipped(r.prd, r.task, "git is missing")
		requireSiteNotice(t, onlyNotice(t, c), alerts.CodeProtectedPathsCheckSkipped, alerts.LevelWarn, append(ids, "git is missing"),
			"Protected paths check skipped", "Automaton "+r.prd.ID+" (Dogfood Automaton), task "+r.task.ID+" (Task 1): the protected paths check did not run: git is missing")
	})
	t.Run("not restored", func(t *testing.T) {
		gitFailsAt := func(sub string, nth int) func(r *uncommittedHoldRig, a *protectedPathsAnswer) {
			return func(r *uncommittedHoldRig, a *protectedPathsAnswer) {
				a.dir = t.TempDir()
				seen := 0
				r.m.driftGit = func(_ context.Context, _ string, args ...string) (string, error) {
					if len(args) > 0 && args[0] == sub {
						seen++
						if seen == nth {
							return "", errors.New("git " + sub + " refused")
						}
					}
					if len(args) > 0 && args[0] == "ls-tree" && sub == "checkout" {
						return "a.go", nil
					}
					return "", nil
				}
			}
		}
		for _, tc := range []struct {
			name      string
			setup     func(r *uncommittedHoldRig, a *protectedPathsAnswer)
			code      *alerts.Code
			hasDetail bool
			cause     string
			paths     string
		}{
			{"no directory", func(r *uncommittedHoldRig, a *protectedPathsAnswer) {}, alerts.CodeProtectedPathsRestoreNoDirectory, false,
				"the paths were not restored: the task has no directory", "a.go, b.go"},
			{"no base commit", func(r *uncommittedHoldRig, a *protectedPathsAnswer) { a.dir = t.TempDir(); a.hold.BaseCommit = "" }, alerts.CodeProtectedPathsRestoreNoBaseCommit, false,
				"the paths were not restored: the hold has no base commit", "a.go, b.go"},
			{"path outside the directory", func(r *uncommittedHoldRig, a *protectedPathsAnswer) {
				a.dir = t.TempDir()
				a.hold.Paths = []string{"../escape.go"}
			}, alerts.CodeProtectedPathsRestoreFailed, true,
				"the paths were not restored: ", "../escape.go"},
			{"base lookup fails", gitFailsAt("ls-tree", 1), alerts.CodeProtectedPathsRestoreFailed, true, "the paths were not restored: ", "a.go, b.go"},
			{"checkout fails", gitFailsAt("checkout", 1), alerts.CodeProtectedPathsRestoreFailed, true, "the paths were not restored: ", "a.go, b.go"},
			{"head lookup fails", gitFailsAt("ls-tree", 2), alerts.CodeProtectedPathsRestoreFailed, true, "the paths were not restored: ", "a.go, b.go"},
			{"remove fails", gitFailsAt("rm", 1), alerts.CodeProtectedPathsRestoreFailed, true, "the paths were not restored: ", "a.go, b.go"},
			{"disk removal fails", func(r *uncommittedHoldRig, a *protectedPathsAnswer) {
				gitFailsAt("none", 1)(r, a)
				if err := os.MkdirAll(filepath.Join(a.dir, "a.go", "inner"), 0o755); err != nil {
					t.Fatal(err)
				}
			}, alerts.CodeProtectedPathsRestoreFailed, true, "the paths were not restored: ", "a.go, b.go"},
			{"restore commit fails", func(r *uncommittedHoldRig, a *protectedPathsAnswer) {
				a.dir = t.TempDir()
				r.m.driftGit = func(context.Context, string, ...string) (string, error) { return "x", nil }
				r.m.mu.Lock()
				r.m.taskCommit = func(context.Context, string, []string, string) (string, error) {
					return "", errors.New("commit refused")
				}
				r.m.mu.Unlock()
			}, alerts.CodeProtectedPathsRestoreCommitFailed, true, "the restore could not be committed: ", "a.go, b.go"},
			{"task cannot run again", func(r *uncommittedHoldRig, a *protectedPathsAnswer) {
				a.dir = t.TempDir()
				a.t = &Task{ID: "gone", Title: "Gone"}
				r.m.driftGit = func(context.Context, string, ...string) (string, error) { return "", nil }
			}, alerts.CodeProtectedPathsRestoreRerunFailed, true, "the task could not be run again: ", "a.go, b.go"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r, c, _, _ := rig(t)
				a := &protectedPathsAnswer{prd: r.prd, t: r.task, hold: ProtectedPathHold{Paths: []string{"a.go", "b.go"}, BaseCommit: "abc"}, actor: "operator"}
				tc.setup(r, a)
				if r.m.answerProtectedPathsReject(context.Background(), a) {
					t.Fatal("the reject was released, want the hold kept")
				}
				n := onlyNotice(t, c)
				want := []string{r.prd.ID, "Dogfood Automaton", a.t.ID, a.t.Title}
				body := "Automaton " + r.prd.ID + " (Dogfood Automaton), task " + a.t.ID + " (" + a.t.Title + "): " + tc.cause
				if tc.hasDetail {
					args := n.Args()
					if len(args) != 6 || args[4] == "" {
						t.Fatalf("args = %q, want six with a detail", args)
					}
					want = append(want, args[4])
					body += args[4]
				}
				want = append(want, tc.paths)
				body += ". The hold stays. Paths: " + tc.paths
				requireSiteNotice(t, n, tc.code, alerts.LevelWarn, want, "Protected paths not restored", body)
				note := ""
				for _, d := range a.prd.Decisions {
					if d.Kind == protectedPathsRejectedDecisionKind {
						note = d.Note
					}
				}
				wantNote := "task " + a.t.ID + ": " + tc.cause
				if tc.hasDetail {
					wantNote += n.Args()[4]
				}
				if note != wantNote+"; the hold stays" {
					t.Fatalf("decision note = %q, want %q", note, wantNote+"; the hold stays")
				}
			})
		}
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesHoldsUncommittedWorkAlerts(t *testing.T) {
	files := []UncommittedFile{{Path: "b.go", Status: "M"}, {Path: "a.go", Status: "M"}}
	rig := func(t *testing.T) (*uncommittedHoldRig, *noticeCatcher) {
		r := newUncommittedHoldRig(t, true)
		c := &noticeCatcher{}
		r.m.SetAlertSink(c.sink)
		return r, c
	}
	t.Run("held for a task", func(t *testing.T) {
		r, c := rig(t)
		if err := r.m.holdForUncommittedWork(r.prd, r.task, files, "files outside the task scope"); err != nil {
			t.Fatal(err)
		}
		requireSiteNotice(t, onlyNotice(t, c), alerts.CodeUncommittedWorkHeld, alerts.LevelWarn,
			[]string{r.prd.ID, "Dogfood Automaton", r.task.ID, "Task 1", "files outside the task scope", "a.go, b.go"}, "Uncommitted work held",
			"Automaton "+r.prd.ID+" (Dogfood Automaton), task "+r.task.ID+" (Task 1): files outside the task scope. Files: a.go, b.go")
	})
	t.Run("held for the worktree", func(t *testing.T) {
		r, c := rig(t)
		r.m.holdAutomatonForUncommittedWork(r.prd, files, "files outside the task scope")
		requireSiteNotice(t, onlyNotice(t, c), alerts.CodeUncommittedWorkHeldAutomaton, alerts.LevelWarn,
			[]string{r.prd.ID, "Dogfood Automaton", "files outside the task scope", "a.go, b.go"}, "Uncommitted work held",
			"Automaton "+r.prd.ID+" (Dogfood Automaton): files outside the task scope. Files: a.go, b.go")
	})
	t.Run("warning for a task", func(t *testing.T) {
		r, c := rig(t)
		r.m.warnUncommittedWork(r.prd, r.task, files, "files outside the task scope")
		requireSiteNotice(t, onlyNotice(t, c), alerts.CodeUncommittedWorkWarning, alerts.LevelWarn,
			[]string{r.prd.ID, "Dogfood Automaton", r.task.ID, "Task 1", "files outside the task scope", "a.go, b.go"}, "Uncommitted work warning",
			"Automaton "+r.prd.ID+" (Dogfood Automaton), task "+r.task.ID+" (Task 1): files outside the task scope. Files: a.go, b.go")
	})
	t.Run("warning for the worktree", func(t *testing.T) {
		r, c := rig(t)
		r.m.warnUncommittedWork(r.prd, nil, files, "files outside the task scope")
		requireSiteNotice(t, onlyNotice(t, c), alerts.CodeUncommittedWorkWarningAutomaton, alerts.LevelWarn,
			[]string{r.prd.ID, "Dogfood Automaton", "files outside the task scope", "a.go, b.go"}, "Uncommitted work warning",
			"Automaton "+r.prd.ID+" (Dogfood Automaton): files outside the task scope. Files: a.go, b.go")
	})
	t.Run("not resolved for a task", func(t *testing.T) {
		r, c := rig(t)
		a := &uncommittedAnswer{prd: r.prd, t: r.task, hold: UncommittedWorkHold{Kind: UncommittedHoldKindTask, Files: []string{"b.go", "a.go"}}, actor: "operator"}
		if r.m.answerUncommittedCommit(context.Background(), a) {
			t.Fatal("the commit answer resolved the hold")
		}
		cause := UncommittedCauseCommitFailed + ": the task " + r.task.ID + " has no directory"
		requireSiteNotice(t, onlyNotice(t, c), alerts.CodeUncommittedWorkNotResolved, alerts.LevelWarn,
			[]string{r.prd.ID, "Dogfood Automaton", r.task.ID, "Task 1", cause, "a.go, b.go"}, "Uncommitted work not resolved",
			"Automaton "+r.prd.ID+" (Dogfood Automaton), task "+r.task.ID+" (Task 1): "+cause+". The hold stays. Files: a.go, b.go")
	})
	t.Run("not resolved for the worktree", func(t *testing.T) {
		r, c := rig(t)
		a := &uncommittedAnswer{prd: r.prd, hold: UncommittedWorkHold{Kind: UncommittedHoldKindWorktree, Files: []string{"b.go", "a.go"}}, actor: "operator"}
		if r.m.answerUncommittedCommit(context.Background(), a) {
			t.Fatal("the commit answer resolved the hold")
		}
		cause := UncommittedCauseCommitFailed + ": the worktree has no directory"
		requireSiteNotice(t, onlyNotice(t, c), alerts.CodeUncommittedWorkNotResolvedAutomaton, alerts.LevelWarn,
			[]string{r.prd.ID, "Dogfood Automaton", cause, "a.go, b.go"}, "Uncommitted work not resolved",
			"Automaton "+r.prd.ID+" (Dogfood Automaton): "+cause+". The hold stays. Files: a.go, b.go")
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesHoldsDecisionDeliveryNoticesCarryTheirCode(t *testing.T) {
	const ids = "automaton=p1 task=t1 question=q-1 session=s-1 reason="
	requireSiteNotice(t, decisionNotTypedNotice("p1", "t1", "q-1", "s-1"), alerts.CodeAutomatonDecisionPromptOnScreen, alerts.LevelWarn,
		[]string{"p1", "t1", "q-1", "s-1"}, "Automaton decision not delivered yet",
		ids+"prompt_on_screen. Nothing was typed because the session shows a prompt or its screen cannot be read. datawatch tries again while the task stays with this worker session and no later question takes over; retries pause while the Automaton is held or the autonomous loop is off. If it stops trying, you get a 'review needed' alert for this question.")
	requireSiteNotice(t, deliveryReviewNotice("p1", "t1", "q-1", "s-1", deliverySendError), alerts.CodeAutomatonDecisionReviewNeeded, alerts.LevelError,
		[]string{"p1", "t1", "q-1", "s-1", "send_error"}, "Automaton decision: review needed",
		"review needed: "+ids+"send_error. datawatch cannot tell that this worker got the decision, or must not type it now, and will not type it again. Check the session and send the decision yourself if it is missing.")
	snap := Task{ID: "t1", PRDID: "p1"}
	e := OwedDecision{QuestionID: "q-1", SessionID: "s-1"}
	requireSiteNotice(t, owedWaitingNotice(snap, e, alerts.CodeAutomatonDecisionOtherQuestionOpen, "q-0"), alerts.CodeAutomatonDecisionOtherQuestionOpen, alerts.LevelWarn,
		[]string{"p1", "t1", "q-1", "s-1", "q-0"}, "Automaton decision not delivered yet",
		ids+"other_question_open. The task also waits for question q-0, which is still open. This decision is typed after that one is decided or expires, or listed as 'review needed' if the worker can no longer get it. Answer or withdraw that question.")
	requireSiteNotice(t, owedWaitingNotice(snap, e, alerts.CodeAutomatonDecisionEarlierLineUnfinished, "q-0"), alerts.CodeAutomatonDecisionEarlierLineUnfinished, alerts.LevelWarn,
		[]string{"p1", "t1", "q-1", "s-1", "q-0"}, "Automaton decision not delivered yet",
		ids+"earlier_line_unfinished. The line for question q-0 is not typed yet. This decision is typed after it, or listed as 'review needed' if the worker can no longer get it.")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesHoldsDeliveryReviewIsHeldWithItsEnglish(t *testing.T) {
	m := cmFixture(t)
	done := m.prepareDeliveryReview("p1", "t1", "q-1", "s-1", deliverySendError)
	m.notices.mu.Lock()
	pending := append([]*deliveryNotice(nil), m.notices.pending...)
	m.notices.mu.Unlock()
	if len(pending) != 1 || pending[0].Level != "error" || pending[0].Title != "Automaton decision: review needed" {
		t.Fatalf("held notices = %+v", pending)
	}
	done(false)
}

func deliveryAlertRow(level, title, prd, task, question, session, reasonAndTail string) string {
	return level + "|" + title + "|automaton=" + prd + " task=" + task + " question=" + question + " session=" + session + " reason=" + reasonAndTail
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesHoldsDecisionDeliveryAlertsReachTheSinkWithTheOldEnglish(t *testing.T) {
	t.Run("refused before typing", func(t *testing.T) {
		f := newDeliveryFixture(t, errRefusedBeforeTyping)
		f.decide(t)
		f.tick()
		sess := f.task(t).SessionID
		al := f.raised()
		want := deliveryAlertRow("warn", "Automaton decision not delivered yet", f.prd.ID, f.task(t).ID, f.qid, sess,
			"prompt_on_screen. Nothing was typed because the session shows a prompt or its screen cannot be read. datawatch tries again while the task stays with this worker session and no later question takes over; retries pause while the Automaton is held or the autonomous loop is off. If it stops trying, you get a 'review needed' alert for this question.")
		if len(al) != 1 || al[0] != want {
			t.Fatalf("alerts = %q\nwant     %q", al, want)
		}
	})
	t.Run("send failed", func(t *testing.T) {
		f := newDeliveryFixture(t, errors.New("send input: exit status 1"))
		f.decide(t)
		f.tick()
		sess := f.task(t).SessionID
		al := f.raised()
		want := deliveryAlertRow("error", "Automaton decision: review needed", f.prd.ID, f.task(t).ID, f.qid, sess,
			"send_error. datawatch cannot tell that this worker got the decision, or must not type it now, and will not type it again. Check the session and send the decision yourself if it is missing.")
		want = want[:len("error|Automaton decision: review needed|")] + "review needed: " + want[len("error|Automaton decision: review needed|"):]
		if len(al) != 1 || al[0] != want {
			t.Fatalf("alerts = %q\nwant     %q", al, want)
		}
	})
	t.Run("task also waits for another question", func(t *testing.T) {
		f := newDeliveryFixture(t)
		q1 := f.qid
		poll := waitLoops["adopted worker wait"](t, f)
		q2 := f.ask(t, "A second decision?")
		poll(f)
		f.answerID(t, q1)
		for i := 0; i < 4; i++ {
			poll(f)
			f.tick()
		}
		al := f.raised()
		want := deliveryAlertRow("warn", "Automaton decision not delivered yet", f.prd.ID, f.task(t).ID, q1, f.task(t).SessionID,
			"other_question_open. The task also waits for question "+q2+", which is still open. This decision is typed after that one is decided or expires, or listed as 'review needed' if the worker can no longer get it. Answer or withdraw that question.")
		if len(al) != 1 || al[0] != want {
			t.Fatalf("alerts = %q\nwant     %q", al, want)
		}
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesHoldsDecisionBehindAnUntypedLineIsNamed(t *testing.T) {
	f := newDeliveryFixture(t, errRefusedBeforeTyping, errRefusedBeforeTyping, errRefusedBeforeTyping, errRefusedBeforeTyping)
	q1 := f.qid
	f.decide(t)
	f.tick()
	q2 := f.ask(t, "One more?")
	f.answerID(t, q2)
	for i := 0; i < 3; i++ {
		f.tick()
	}
	for _, row := range f.raised() {
		if row == deliveryAlertRow("warn", "Automaton decision not delivered yet", f.prd.ID, f.task(t).ID, q2, f.task(t).SessionID,
			"earlier_line_unfinished. The line for question "+q1+" is not typed yet. This decision is typed after it, or listed as 'review needed' if the worker can no longer get it.") {
			return
		}
	}
	t.Fatalf("no alert names %s as waiting behind the line of %s: %q", q2, q1, f.raised())
}
