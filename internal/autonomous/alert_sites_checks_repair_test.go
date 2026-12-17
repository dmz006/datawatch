package autonomous

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/mergeshadow"
)

const requestWatchAlertTitle = "Automaton model request is not progressing"

func requireSiteNotice(t *testing.T, n alerts.Notice, code *alerts.Code, level alerts.Level, args []string, title, body string) {
	t.Helper()
	if n.Code() != code.Name() || n.Level() != level || !reflect.DeepEqual(n.Args(), args) {
		t.Fatalf("notice = code %q level %q args %q, want %q %q %q", n.Code(), n.Level(), n.Args(), code.Name(), level, args)
	}
	if gt, gb := n.Text(); gt != title || gb != body {
		t.Fatalf("Text() = %q, %q, want %q, %q", gt, gb, title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesClosedWorkCheckCarriesCodeAndValues(t *testing.T) {
	m, c := levelFixture(t)
	m.alertOutcomeFindings(OutcomeCheckReport{Findings: []OutcomeFinding{
		{Automaton: "p1", Kind: "never_shipped", Detail: "nothing landed"},
		{Kind: "daemon_older_than_shipped", Detail: "the daemon is older"},
	}})
	got := c.take()
	if len(got) != 2 {
		t.Fatalf("sink took %d notices, want 2", len(got))
	}
	requireSiteNotice(t, got[0], alerts.CodeClosedWorkCheck, alerts.LevelWarn, []string{"never shipped", "p1", "nothing landed"},
		"Closed work check: never shipped", "Automaton p1: nothing landed")
	requireSiteNotice(t, got[1], alerts.CodeClosedWorkCheckDaemon, alerts.LevelWarn, []string{"daemon older than shipped", "the daemon is older"},
		"Closed work check: daemon older than shipped", "daemon: the daemon is older")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesDependencyUpdateCouldNotStartCarriesCodeAndValues(t *testing.T) {
	h := newDUHarness(t, t.TempDir())
	var got []alerts.Notice
	h.c.alertFn = func(n alerts.Notice) string {
		got = append(got, n)
		return ""
	}
	h.tick("2026-11-14 20:00")
	h.tick("2026-11-16 05:00")
	h.tick("2026-11-23 05:00")
	if len(got) == 0 {
		t.Fatal("no could-not-start alert was raised")
	}
	args := got[0].Args()
	if len(args) != 2 || args[0] == "" || args[1] == "" {
		t.Fatalf("args = %q, want the scheduled time and the reason", args)
	}
	requireSiteNotice(t, got[0], alerts.CodeDependencyUpdateNotStarted, alerts.LevelWarn, args,
		"Dependency update could not start",
		"The weekly dependency update scheduled for "+args[0]+" could not start: "+args[1])
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesDependencyUpdateReportCarriesCodeAndValues(t *testing.T) {
	var got []alerts.Notice
	a := &DependencyUpdateAlerter{Alert: func(n alerts.Notice) { got = append(got, n) }}
	a.Raise("run1", "Weekly", DependencyUpdateReport{Outcome: DependencyUpdateNeedsAttention, Summary: "one failed"}, false)
	a.Raise("run2", "Weekly", DependencyUpdateReport{Outcome: DependencyUpdateUpdated, Summary: "all updated"}, true)
	if len(got) != 2 {
		t.Fatalf("took %d notices, want 2", len(got))
	}
	requireSiteNotice(t, got[0], alerts.CodeDependencyUpdateReport, alerts.LevelWarn, []string{"Weekly", "one failed", "needs_attention"},
		"Dependency update: Weekly — one failed",
		`The weekly dependency update Automaton "Weekly" finished with outcome needs_attention (one failed). Open it to review the change or answer its question.`)
	requireSiteNotice(t, got[1], alerts.CodeDependencyUpdateReport, alerts.LevelInfo, []string{"Weekly", "all updated", "updated"},
		"Dependency update: Weekly — all updated",
		`The weekly dependency update Automaton "Weekly" finished with outcome updated (all updated). Open it to review the change or answer its question.`)
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesGateRepairCarriesCodeAndValues(t *testing.T) {
	var got []alerts.Notice
	g := NewGateRepairer(GateRepairDeps{Alert: func(n alerts.Notice) { got = append(got, n) }}, "")
	g.alertSeen("k1", GateRepairInput{}, GateRepairOutcome{Kind: RepairWould, Subject: "a1 / t1", Class: GateFailureClass("missing_helper"), Found: "the helper is missing", Would: "write the helper"})
	g.alertSeen("k2", GateRepairInput{}, GateRepairOutcome{Kind: RepairSkippedUnsafe, Subject: "a1 / t2", Class: GateFailureUnknown, Found: "no known shape", Done: "held: no known failure shape matched the gate output"})
	if len(got) != 2 {
		t.Fatalf("took %d notices, want 2", len(got))
	}
	requireSiteNotice(t, got[0], alerts.CodeGateRepairFound, alerts.LevelWarn,
		[]string{"a1 / t1", "missing_helper", "the helper is missing", "write the helper"},
		"Gate repair found: a1 / t1",
		`The gate failed with the "missing_helper" shape: the helper is missing. In report mode the engine would: write the helper. Nothing was changed.`)
	requireSiteNotice(t, got[1], alerts.CodeGateRepairHeld, alerts.LevelWarn,
		[]string{"a1 / t2", string(GateFailureUnknown), "no known shape", "held: no known failure shape matched the gate output"},
		"Gate repair held: a1 / t2",
		`The gate failed with the "`+string(GateFailureUnknown)+`" shape: no known shape. held: no known failure shape matched the gate output A person needs to look at it.`)
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesHousekeepingRepairsCarryCodeAndValues(t *testing.T) {
	m, c := levelFixture(t)
	prd, err := m.store.CreatePRD("spec", "/p", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	prd.Status = PRDArchived
	prd.Title = "My Automaton"
	if err := m.store.SavePRD(prd); err != nil {
		t.Fatal(err)
	}
	cand := UnarchiveCandidate{ID: prd.ID, Branch: "automaton/x", Commits: 2, RestoreTo: PRDCompleted}
	if err := (ManagerUnarchiveOps{M: m}).Restore(context.Background(), cand); err != nil {
		t.Fatal(err)
	}
	got := c.take()
	if len(got) != 1 {
		t.Fatalf("took %d notices, want 1", len(got))
	}
	requireSiteNotice(t, got[0], alerts.CodeHousekeepingRepairUnarchived, alerts.LevelInfo,
		[]string{"My Automaton", "automaton/x", "2", "completed"},
		"Housekeeping repair unarchived an Automaton",
		`"My Automaton" was archived while branch automaton/x still carried 2 unlanded commit(s); it is back at completed. To undo, archive it again as the operator.`)

	var skipped []alerts.Notice
	r := NewRepairer(RepairerHooks{Alert: func(n alerts.Notice) { skipped = append(skipped, n) }})
	r.alertOnce("k3", "stuck", RepairFinding{Subject: "lane-1", Summary: "a lane is stuck", Unsafe: true, UnsafeReason: "it holds a live session"})
	if len(skipped) != 1 {
		t.Fatalf("took %d notices, want 1", len(skipped))
	}
	requireSiteNotice(t, skipped[0], alerts.CodeHousekeepingRepairSkipped, alerts.LevelWarn,
		[]string{"lane-1", "stuck", "a lane is stuck", "it holds a live session"},
		"Housekeeping repair skipped: lane-1",
		"The stuck repair found a stuck state it will not touch on its own: a lane is stuck. Reason: it holds a live session. A person needs to look at it.")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesIDReuseCarriesCodeAndValues(t *testing.T) {
	repo, worktrees := idTestRepo(t), t.TempDir()
	cfg := DefaultConfig()
	cfg.WorktreeBaseRepo, cfg.WorktreeDir = repo, worktrees
	m := idTestManager(t, t.TempDir(), cfg)
	reused := idTestPRD(t, m.Store(), "reused id")
	old := time.Now().Add(-96 * time.Hour)
	folder := filepath.Join(worktrees, reused.ID)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(folder, old, old); err != nil {
		t.Fatal(err)
	}
	c := &noticeCatcher{}
	m.SetAlertSink(c.sink)
	m.ReportIDReuse()
	got := c.take()
	if len(got) != 1 {
		t.Fatalf("took %d notices, want 1", len(got))
	}
	args := got[0].Args()
	if len(args) != 3 || args[0] != "1" || args[1] != "docs/howto/autonomous-recovery.md" || !strings.HasPrefix(args[2], reused.ID+": record created ") {
		t.Fatalf("args = %q", args)
	}
	requireSiteNotice(t, got[0], alerts.CodeAutomatonIDReused, alerts.LevelWarn, args,
		"An Automaton id was issued more than once",
		"1 record(s) have a branch or worktree folder that is older than the record, so the id was in use before. Nothing was changed. Do not run, delete or clean up these records until the older work has been saved (see docs/howto/autonomous-recovery.md).\n"+args[2])
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesIDReuseListsTheFirstTwentyAndCountsTheRest(t *testing.T) {
	var records []string
	for i := 0; i < idReuseAlertMax; i++ {
		records = append(records, "r: line")
	}
	lines := strings.Join(records, "\n")
	requireSiteNotice(t, idReuseNotice(idReuseAlertMax, records), alerts.CodeAutomatonIDReused, alerts.LevelWarn,
		[]string{"20", "docs/howto/autonomous-recovery.md", lines},
		"An Automaton id was issued more than once",
		"20 record(s) have a branch or worktree folder that is older than the record, so the id was in use before. Nothing was changed. Do not run, delete or clean up these records until the older work has been saved (see docs/howto/autonomous-recovery.md).\n"+lines)
	requireSiteNotice(t, idReuseNotice(idReuseAlertMax+3, records), alerts.CodeAutomatonIDReusedMore, alerts.LevelWarn,
		[]string{"23", "docs/howto/autonomous-recovery.md", lines, "3"},
		"An Automaton id was issued more than once",
		"23 record(s) have a branch or worktree folder that is older than the record, so the id was in use before. Nothing was changed. Do not run, delete or clean up these records until the older work has been saved (see docs/howto/autonomous-recovery.md).\n"+lines+"\n3 more are listed in the daemon log.")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesIntermittentDefectCarriesCodeAndValues(t *testing.T) {
	m, c := levelFixture(t)
	withMessage := mergeshadow.IntermittentDefect{Test: "TestFlaky", Commit: "abc123", Date: "2026-11-13", Message: "got 2, want 1"}
	without := mergeshadow.IntermittentDefect{Test: "TestOther", Commit: "def456", Date: "2026-11-14"}
	m.raiseIntermittentDefectAlerts([]mergeshadow.IntermittentDefect{withMessage, without})
	got := c.take()
	if len(got) != 2 {
		t.Fatalf("took %d notices, want 2", len(got))
	}
	requireSiteNotice(t, got[0], alerts.CodeIntermittentDefectFailure, alerts.LevelWarn,
		[]string{"TestFlaky", "abc123", "2026-11-13", "got 2, want 1"},
		"TestFlaky",
		"This test failed on the first run of the merge shadow test gate and passed on the rerun, so the Automaton's merge is not blocked. It is a defect in the test or the code. Commit under test: abc123. Date: 2026-11-13. Failure: got 2, want 1 The record is on the Housekeeping repairs card.")
	requireSiteNotice(t, got[1], alerts.CodeIntermittentDefect, alerts.LevelWarn,
		[]string{"TestOther", "def456", "2026-11-14"},
		"TestOther",
		"This test failed on the first run of the merge shadow test gate and passed on the rerun, so the Automaton's merge is not blocked. It is a defect in the test or the code. Commit under test: def456. Date: 2026-11-14. The record is on the Housekeeping repairs card.")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesPlanLinkWarningsCarryCodeAndValues(t *testing.T) {
	r := newPlanLinkRig(t)
	ids := []string{r.create(), r.create()}
	r.wire()
	c := &noticeCatcher{}
	r.m.SetAlertSink(c.sink)
	r.pass()
	got := c.take()
	if len(got) != 1 {
		t.Fatalf("first pass took %d notices, want the one summary", len(got))
	}
	requireSiteNotice(t, got[0], alerts.CodeAutomataNotLinkedToPlan, alerts.LevelWarn,
		[]string{"2", "datawatch plan attach <plan> --automaton <id>"},
		"Automata not linked to a plan",
		"2 Automata are not linked to a plan. Attach each with: datawatch plan attach <plan> --automaton <id>. Nothing is held.")

	later := r.create()
	got = c.take()
	if len(got) != 2 {
		t.Fatalf("a new Automaton took %d notices in all, want 2 (ids %v)", len(got), ids)
	}
	got = got[1:]
	args := got[0].Args()
	if len(args) != 3 || args[1] != later || args[2] != "datawatch plan attach <plan> --automaton "+later {
		t.Fatalf("args = %q", args)
	}
	requireSiteNotice(t, got[0], alerts.CodeAutomatonNotLinkedToPlan, alerts.LevelWarn, args,
		"Automaton not linked to a plan",
		`Automaton "`+args[0]+`" (`+later+`) is not linked to a plan. Attach it with: datawatch plan attach <plan> --automaton `+later)
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesReleaseCIRedCarriesCodeAndValues(t *testing.T) {
	fx := newReleaseCIFallbackFixture(t)
	c := &noticeCatcher{}
	fx.m.SetAlertSink(c.sink)
	rec := fx.release(ReleaseCIRed, "minor")
	if !fx.m.applyReleaseCIFallback(rec, fx.pushed.Add(10*time.Minute), 30) {
		t.Fatal("the fall-back did not fire")
	}
	got := c.take()
	if len(got) != 1 {
		t.Fatalf("took %d notices, want 1", len(got))
	}
	requireSiteNotice(t, got[0], alerts.CodeReleaseCIRed, alerts.LevelError,
		[]string{"datawatch", "v9.1.0", "minor", "10", "abc1234"},
		"Release CI red: datawatch v9.1.0 (minor)",
		"Release v9.1.0 for project datawatch went red 10 min after the push (commit abc1234). The minor release approval is now ask for this project.")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRepoCIWatchUnresolvedCarriesCodeAndValues(t *testing.T) {
	dir := t.TempDir()
	m, c, _ := newAlertHarness(t, dir, RepoCIWatchConfig{Mode: "on", Repos: []string{dir}, PollSeconds: 60, AlertMinutes: ptrInt(30)})
	var got []alerts.Notice
	c.alertFn = func(n alerts.Notice) string {
		got = append(got, n)
		return ""
	}
	nc := &nowControl{now: time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)}
	c.now = func() time.Time { return nc.now }
	oneFailingRun(m)
	c.repoCIWatchPass()
	nc.advance(31 * time.Minute)
	c.repoCIWatchPass()
	if len(got) != 1 {
		t.Fatalf("took %d notices, want 1", len(got))
	}
	rec := findRecordByRun(t, m, "300")
	first := rec.FirstSeenAt.UTC().Format("2006-01-02 15:04:05 UTC")
	args := []string{rec.Repo, rec.RefKind, rec.RefName, rec.Workflow, rec.Status, rec.RunID, rec.Classification, first, rec.RunURL}
	requireSiteNotice(t, got[0], alerts.CodeCIWatchRunUnresolved, alerts.LevelWarn, args,
		"CI watch: "+rec.Repo+" — "+rec.RefKind+" "+rec.RefName+"@"+rec.Workflow+"/"+rec.Status+" run "+rec.RunID+" unresolved",
		"Automaton is watching the CI of "+rec.Repo+"; run "+rec.RunID+" (workflow "+rec.Workflow+", "+rec.RefKind+"@"+rec.RefName+") has been "+rec.Status+" with classification "+rec.Classification+" since "+first+".\nRun: "+rec.RunURL+"\nThe watch cancels hung runs, reruns infra failures within the retry budget and deletes only runs a later green run superseded; it will not touch this run further until it is resolved, superseded or budget changes.")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRepoCIWatchOverdueCarriesCodeAndValues(t *testing.T) {
	since := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	last := time.Date(2026, 11, 9, 11, 0, 0, 0, time.UTC)
	repos := []string{"/r/a", "/r/b"}
	tail := "The watch cannot see new CI runs until a poll succeeds again; check the repository paths, their origin remotes and GitHub access."
	requireSiteNotice(t, repoCIWatchOverdueNotice(repos, last, since), alerts.CodeCIWatchPollOverdue, alerts.LevelWarn,
		[]string{"2026-11-09 12:00:00 UTC", "2026-11-09 11:00:00 UTC", "/r/a, /r/b"},
		"CI watch: repository poll overdue",
		"Automaton has not completed a CI poll of its watched repositories since 2026-11-09 12:00:00 UTC (last successful poll: 2026-11-09 11:00:00 UTC).\nRepositories: /r/a, /r/b\n"+tail)
	requireSiteNotice(t, repoCIWatchOverdueNotice(repos, time.Time{}, since), alerts.CodeCIWatchPollOverdueNever, alerts.LevelWarn,
		[]string{"2026-11-09 12:00:00 UTC", "/r/a, /r/b"},
		"CI watch: repository poll overdue",
		"Automaton has not completed a CI poll of its watched repositories since 2026-11-09 12:00:00 UTC (last successful poll: never).\nRepositories: /r/a, /r/b\n"+tail)

	m, c, _, nc := overdueHarness(t, RepoCIWatchConfig{Mode: "on", PollSeconds: 60, AlertMinutes: ptrInt(5)})
	var got []alerts.Notice
	c.alertFn = func(n alerts.Notice) string {
		got = append(got, n)
		return ""
	}
	overdueRuns(m, true)
	c.repoCIWatchPass()
	nc.advance(60*time.Second + 5*time.Minute + time.Second)
	c.repoCIWatchOverdueCheck()
	if len(got) != 1 || got[0].Code() != alerts.CodeCIWatchPollOverdue.Name() || got[0].Level() != alerts.LevelWarn {
		t.Fatalf("overdue check took %d notices (%v), want one warn %s", len(got), got, alerts.CodeCIWatchPollOverdue.Name())
	}
	if args := got[0].Args(); len(args) != 3 || args[2] != m.Config().Automation.RepoCIWatch.Repos[0] {
		t.Fatalf("args = %q, want the watched repository third", args)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRequestWatchNoProgressCarriesCodeAndValues(t *testing.T) {
	for _, asked := range []bool{false, true} {
		r := newRequestWatchRig(t, asked)
		c := &noticeCatcher{}
		r.m.SetAlertSink(c.sink)
		r.m.RaiseRequestWatchNoProgress(r.obs(rwTestEpisodeStart))
		got := c.take()
		if len(got) != 1 {
			t.Fatalf("asked=%v: took %d notices, want 1", asked, len(got))
		}
		head := []string{"Nightly rebuild", r.prdID, "Compile the parser", "t1", "worker", rwTestNode, rwTestModel, "31 minutes", "30 minutes"}
		start := "Automaton: Nightly rebuild (" + r.prdID + ")\nTask: Compile the parser (t1)\nRole: worker\nNode: " + rwTestNode + "\nModel: " + rwTestModel + "\nNo progress for: 31 minutes (limit 30 minutes)\nWays to act: keep waiting, since a slow request may still finish"
		if asked {
			requireSiteNotice(t, got[0], alerts.CodeAutomatonRequestNotProgressingAsked, alerts.LevelWarn, head, requestWatchAlertTitle,
				start+", or answer the operator question for the task. Answering only records your choice; this release performs nothing, so you act by hand.")
			continue
		}
		args := got[0].Args()
		if len(args) != 10 || !reflect.DeepEqual(args[:9], head) || args[9] == "" {
			t.Fatalf("args = %q, want the nine values and the option labels", args)
		}
		requireSiteNotice(t, got[0], alerts.CodeAutomatonRequestNotProgressing, alerts.LevelWarn, args, requestWatchAlertTitle,
			start+". The options are: "+args[9]+". This release only reports the situation and performs nothing, so you act by hand.")
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesSecurityFailureCarriesCodeAndValues(t *testing.T) {
	full := SecurityFailureReport{
		Dependency: "lodash", AdvisoryIDs: []string{"GHSA-1", "GHSA-2"}, Workflow: "security.yml", RunURL: "https://example.test/run/5", SHA: "abc123",
		PublishedAt: "2026-11-01", FixedVersion: "4.17.21", RegistryFound: true, RegistryID: "REG-1", RegistryFirstAdded: "2026-10-01",
		RegistryAdded: "2026-10-02", RegistryExpires: "2027-01-01", LookupError: "timeout", Recommendation: "upgrade lodash", Note: "pinned",
	}
	requireSiteNotice(t, securityFailureAlertNotice(full, "Build it"), alerts.CodeAutomatonSecurityFailureStopped, alerts.LevelWarn,
		[]string{"Build it", "lodash", "abc123", "security.yml", "https://example.test/run/5", "lodash", "GHSA-1, GHSA-2", "2026-11-01",
			"REG-1 (first added 2026-10-01, added 2026-10-02, expires 2027-01-01)", "Fixed version: 4.17.21\n", "Advisory lookup failed: timeout\n", "upgrade lodash", "\nNote: pinned"},
		`Automaton "Build it" stopped: security failure in lodash`,
		"Automaton \"Build it\" was stopped (blocked) because a security run failed on its commit abc123.\nWorkflow: security.yml\nRun: https://example.test/run/5\nDependency: lodash\nAdvisory: GHSA-1, GHSA-2\nPublished: 2026-11-01\nRegistry entry: REG-1 (first added 2026-10-01, added 2026-10-02, expires 2027-01-01)\nFixed version: 4.17.21\nAdvisory lookup failed: timeout\nRecommendation: upgrade lodash\nNote: pinned")

	bare := SecurityFailureReport{Workflow: "security.yml", RunURL: "https://example.test/run/6", SHA: "def456", RegistryError: "bad file", Recommendation: "stop"}
	requireSiteNotice(t, securityFailureAlertNotice(bare, ""), alerts.CodeAutomatonSecurityFailure, alerts.LevelWarn,
		[]string{"security.yml", "security.yml", "def456", "https://example.test/run/6", "unknown", "unknown", "unknown", "unreadable (bad file)", "", "", "stop", ""},
		"Automaton security failure: security.yml (security.yml)",
		"Automaton stopped nothing: a security run failed on commit def456 and no Automaton was stopped.\nWorkflow: security.yml\nRun: https://example.test/run/6\nDependency: unknown\nAdvisory: unknown\nPublished: unknown\nRegistry entry: unreadable (bad file)\nRecommendation: stop")

	none := SecurityFailureReport{Workflow: "w.yml", SHA: "s", Recommendation: "r"}
	if _, body := securityFailureAlertNotice(none, "").Text(); !strings.Contains(body, "\nRegistry entry: none\nRecommendation: r") {
		t.Fatalf("body = %q, want the none registry line", body)
	}

	h := newSecPassHarness(t, SecurityFailureModeOn, riskRegistryFixture)
	h.advResult = SecurityFailureAdvisoryResult{PublishedDate: "2031-03-04T05:06:07Z"}
	h.addRecord("security-scan")
	h.addLinkedPRD()
	var got []alerts.Notice
	h.c.alertFn = func(n alerts.Notice) string {
		got = append(got, n)
		return "al-1"
	}
	h.c.securityFailurePass()
	if len(got) != 1 || got[0].Code() != alerts.CodeAutomatonSecurityFailureStopped.Name() || got[0].Level() != alerts.LevelWarn {
		t.Fatalf("pass took %d notices (%v), want one warn %s", len(got), got, alerts.CodeAutomatonSecurityFailureStopped.Name())
	}
}
