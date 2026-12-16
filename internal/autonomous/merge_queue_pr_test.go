package autonomous

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/git"
	"github.com/dmz006/datawatch/internal/git/hosttest"
)

func prGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	args = append([]string{"-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)
	return strings.TrimSpace(gitT(t, dir, args...))
}

func prProject(t *testing.T) (*hosttest.Host, git.Target) {
	t.Helper()
	root := t.TempDir()
	bare, copyDir := filepath.Join(root, "remote.git"), filepath.Join(root, "copy")
	prGit(t, root, "init", "-q", "--bare", "-b", "main", bare)
	prGit(t, root, "clone", "-q", bare, copyDir)
	prGit(t, copyDir, "checkout", "-q", "-b", "main")
	writeFileT(t, copyDir, "README", "start\n")
	prGit(t, copyDir, "add", "README")
	prGit(t, copyDir, "commit", "-q", "-m", "start")
	prGit(t, copyDir, "push", "-q", "origin", "main")
	return hosttest.New(t, bare), git.Target{
		Host: git.GitHostConfig{Name: "stand-in", Kind: "github"}, Repo: "owner/repo", Dir: copyDir, Remote: "origin",
	}
}

func prBranch(t *testing.T, dir, branch string) string {
	t.Helper()
	prGit(t, dir, "checkout", "-q", "-b", branch, "main")
	file := strings.ReplaceAll(branch, "/", "-")
	writeFileT(t, dir, file, "work\n")
	prGit(t, dir, "add", file)
	prGit(t, dir, "commit", "-q", "-m", "work")
	tip := prGit(t, dir, "rev-parse", "HEAD")
	prGit(t, dir, "checkout", "-q", "main")
	return tip
}

func prEntry(automaton, tip string) MergeQueueEntry {
	e := queueEntry(automaton, tip)
	e.LandingKind = LandingKindPullRequest
	return e
}

func mustMove(t *testing.T, q *MergeQueue, id string, mv MergeQueueMove) MergeQueueEntry {
	t.Helper()
	e, err := q.Move(id, mv)
	if err != nil {
		t.Fatalf("Move to %s: %v", mv.State, err)
	}
	return e
}

func mustRefuse(t *testing.T, q *MergeQueue, id string, mv MergeQueueMove) {
	t.Helper()
	if _, err := q.Move(id, mv); err == nil {
		t.Fatalf("Move to %s must be refused", mv.State)
	}
}

// Source: pull-request landing design, section 2 "The pull-request kind of the queue entry" and design read 2 section 2 change 4.
func TestPullRequestEntryMovesThroughEveryStateAndSurvivesARestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	var audits []map[string]any
	q := openQueue(t, openQueueManager(t, dir, &audits), "alpha")
	host, target := prProject(t)

	e, _, err := q.Add(prEntry("a1", "tip1"))
	if err != nil {
		t.Fatal(err)
	}
	mustRefuse(t, q, e.ID, MergeQueueMove{State: MergeQueueMerged, MergeCommit: "c", PullRequest: MergeQueuePullRequest{PRID: "1"}})
	mustRefuse(t, q, e.ID, MergeQueueMove{State: MergeQueueToOpen})
	mustMove(t, q, e.ID, MergeQueueMove{State: MergeQueueRefreshing, RunID: "run1"})
	mustMove(t, q, e.ID, MergeQueueMove{State: MergeQueueChecking})
	e = mustMove(t, q, e.ID, MergeQueueMove{State: MergeQueueToOpen, PullRequest: MergeQueuePullRequest{
		Host: "stand-in", PushedBranch: "automaton/a1", RefreshedTip: "tip1"}})

	mustRefuse(t, q, e.ID, MergeQueueMove{State: MergeQueueChecksPending, PullRequest: MergeQueuePullRequest{PRID: "1"}})
	tip := prBranch(t, target.Dir, "automaton/a1")
	pushed, err := host.PushBranch(ctx, target, "automaton/a1", tip)
	if err != nil || !pushed.Pushed {
		t.Fatalf("push: %+v %v", pushed, err)
	}
	pr, err := host.OpenPullRequest(ctx, target, "main", "automaton/a1", "title", "body")
	if err != nil {
		t.Fatal(err)
	}
	mustRefuse(t, q, e.ID, MergeQueueMove{State: MergeQueueChecksPending, PullRequest: MergeQueuePullRequest{PRID: pr.ID, PushedTip: pushed.RemoteTip}})
	mustRefuse(t, q, e.ID, MergeQueueMove{State: MergeQueueReviewPending, PullRequest: MergeQueuePullRequest{PRID: pr.ID, PushedTip: pushed.RemoteTip}})
	mustRefuse(t, q, e.ID, MergeQueueMove{State: MergeQueueChecksPending, PullRequest: MergeQueuePullRequest{PushedTip: pushed.RemoteTip, ApprovedWords: "go"}})
	mustRefuse(t, q, e.ID, MergeQueueMove{State: MergeQueueChecksPending, PullRequest: MergeQueuePullRequest{PRID: pr.ID, ApprovedWords: "go"}})
	opened := time.Now().UTC().Truncate(time.Second)
	e = mustMove(t, q, e.ID, MergeQueueMove{State: MergeQueueChecksPending, PullRequest: MergeQueuePullRequest{
		PRID: pr.ID, PRURL: pr.URL, PushedTip: pushed.RemoteTip, Checks: string(git.ChecksPending), HostState: string(git.PullRequestOpen),
		OpenedAt: opened, LastReadAt: opened, ApprovedWords: "open the pull request for a1"}})

	host.SetChecks(pr.ID, git.ChecksAnswer{State: git.ChecksSuccess, Count: 2})
	checks, _ := host.ReadChecks(ctx, target, pr.ID)
	e = mustMove(t, q, e.ID, MergeQueueMove{State: MergeQueueReviewPending, PullRequest: MergeQueuePullRequest{
		Checks: string(checks.State), Review: string(git.ReviewPending), LastReadAt: opened.Add(time.Minute)}})
	e = mustMove(t, q, e.ID, MergeQueueMove{State: MergeQueueReviewPending, PullRequest: MergeQueuePullRequest{LastReadAt: opened.Add(2 * time.Minute)}})
	if e.PRID != pr.ID || e.Checks != "success" || e.Review != "pending" || e.ApprovedWords == "" || !e.LastReadAt.After(e.OpenedAt) {
		t.Fatalf("after reads = %+v", e)
	}

	mustMove(t, q, e.ID, MergeQueueMove{State: MergeQueueRefreshing, Reason: "the host says it conflicts"})
	mustMove(t, q, e.ID, MergeQueueMove{State: MergeQueueChecking})
	e = mustMove(t, q, e.ID, MergeQueueMove{State: MergeQueueChecksPending, PullRequest: MergeQueuePullRequest{
		RefreshedTip: "tip2", PushedTip: pushed.RemoteTip}})
	e = mustMove(t, q, e.ID, MergeQueueMove{State: MergeQueueReviewPending})

	host.Merge(pr.ID, git.MergeMethodSquash)
	merge, err := host.ReadMerge(ctx, target, pr.ID)
	if err != nil || merge.State != git.PullRequestMerged {
		t.Fatalf("merge read: %+v %v", merge, err)
	}
	mustRefuse(t, q, e.ID, MergeQueueMove{State: MergeQueueMerged, PullRequest: MergeQueuePullRequest{HostState: "merged"}})
	e = mustMove(t, q, e.ID, MergeQueueMove{State: MergeQueueMerged, MergeCommit: merge.MergeCommit,
		PullRequest: MergeQueuePullRequest{HostState: string(merge.State), MergeMethod: string(merge.Method)}})
	mustRefuse(t, q, e.ID, MergeQueueMove{State: MergeQueueSentBack})
	e = mustMove(t, q, e.ID, MergeQueueMove{State: MergeQueueLanded, Reason: "the host's merge is on main"})
	if e.MergeCommit != merge.MergeCommit || e.MergeMethod != "squash" || e.HostState != "merged" || e.PushedBranch != "automaton/a1" || e.Host != "stand-in" ||
		e.PRURL != pr.URL || e.RefreshedTip != "tip2" || e.PushedTip != pushed.RemoteTip || !e.OpenedAt.Equal(opened) {
		t.Fatalf("landed entry = %+v", e)
	}

	second, _, err := q.Add(prEntry("a2", "tip9"))
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range []MergeQueueState{MergeQueueRefreshing, MergeQueueChecking, MergeQueueToOpen} {
		mustMove(t, q, second.ID, MergeQueueMove{State: st})
	}
	mustMove(t, q, second.ID, MergeQueueMove{State: MergeQueueChecksPending, PullRequest: MergeQueuePullRequest{
		PRID: "2", PushedTip: "tip9", ApprovedWords: "go"}})
	mustMove(t, q, second.ID, MergeQueueMove{State: MergeQueueClosedWithoutMerge, PullRequest: MergeQueuePullRequest{HostState: string(git.PullRequestClosed)}})
	mustRefuse(t, q, second.ID, MergeQueueMove{State: MergeQueueMerged, MergeCommit: "c"})
	second = mustMove(t, q, second.ID, MergeQueueMove{State: MergeQueueSentBack, Reason: "closed on the host"})

	direct, _, err := q.Add(queueEntry("a3", "tip3"))
	if err != nil {
		t.Fatal(err)
	}
	mustRefuse(t, q, direct.ID, MergeQueueMove{State: MergeQueueToOpen})

	want, err := q.List()
	if err != nil || len(want) != 3 {
		t.Fatalf("entries = %d err=%v", len(want), err)
	}
	got, err := openQueue(t, openQueueManager(t, dir, nil), "alpha").List()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("after restart:\n%+v\nwant\n%+v\nerr=%v", got, want, err)
	}
	for _, a := range audits {
		if a["to"] == "merged" && a["pr_id"] != pr.ID {
			t.Fatalf("the audit line of the merge does not name the pull request: %v", a)
		}
	}
}

// Source: design read 2 section 2 change 4: an entry file written before the pull-request fields still loads.
func TestQueueFileWrittenBeforeThePullRequestFieldsStillLoads(t *testing.T) {
	dir := t.TempDir()
	m := openQueueManager(t, dir, nil)
	path := filepath.Join(dir, "autonomous", "merge-queue-alpha.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	old := `[{"id":"e1","project":"alpha","automaton_id":"a1","branch":"b","tip":"t","basis":"review_passed","plan_position":0,
"landing_kind":"pull_request","target_branch":"main","state":"checking","attempts":1,
"entered_at":"2026-12-01T10:00:00Z","state_at":"2026-12-01T10:00:00Z"}]`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	q := openQueue(t, m, "alpha")
	list, err := q.List()
	if err != nil || len(list) != 1 || list[0].State != MergeQueueChecking || list[0].PRID != "" || !list[0].OpenedAt.IsZero() {
		t.Fatalf("old file = %+v err=%v", list, err)
	}
	if e := mustMove(t, q, "e1", MergeQueueMove{State: MergeQueueToOpen}); e.State != MergeQueueToOpen {
		t.Fatalf("moved = %+v", e)
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "pr_id") || strings.Contains(string(data), "opened_at") {
		t.Fatalf("empty pull-request fields must not be written: %s", data)
	}
}

// Source: pull-request landing design, section 2: a failed check read is sent back; the landing queue pass withdraws a waiting entry.
func TestPullRequestEntryIsSentBackOnAFailedCheckOrWithdrawnWhileWaiting(t *testing.T) {
	q := openQueue(t, openQueueManager(t, t.TempDir(), nil), "alpha")
	failed, _, err := q.Add(prEntry("a1", "tip1"))
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range []MergeQueueState{MergeQueueRefreshing, MergeQueueChecking} {
		mustMove(t, q, failed.ID, MergeQueueMove{State: st})
	}
	mustMove(t, q, failed.ID, MergeQueueMove{State: MergeQueueChecksPending, PullRequest: MergeQueuePullRequest{
		PRID: "1", PushedTip: "tip1", ApprovedWords: "go"}})
	mustMove(t, q, failed.ID, MergeQueueMove{State: MergeQueueSentBack, Reason: "a check failed",
		PullRequest: MergeQueuePullRequest{Checks: string(git.ChecksFailure)}})

	waiting, _, err := q.Add(prEntry("a2", "tip2"))
	if err != nil {
		t.Fatal(err)
	}
	mustMove(t, q, waiting.ID, MergeQueueMove{State: MergeQueueWithdrawn, Reason: "its branch moved"})
}

// Source: pull-request landing design, section 2 "The path of one entry"; design read 2 section 2 changes 3 and 4; ruling R1.
func TestPullRequestEntryTakesOnlyTheMovesOfItsPath(t *testing.T) {
	walk := []MergeQueueState{MergeQueueRefreshing, MergeQueueChecking, MergeQueueToOpen, MergeQueueChecksPending}
	reach := map[MergeQueueState][]MergeQueueState{
		MergeQueueWaiting:            nil,
		MergeQueueRefreshing:         walk[:1],
		MergeQueueChecking:           walk[:2],
		MergeQueueToOpen:             walk[:3],
		MergeQueueChecksPending:      walk,
		MergeQueueReviewPending:      append(slices.Clone(walk), MergeQueueReviewPending),
		MergeQueueMerged:             append(slices.Clone(walk), MergeQueueMerged),
		MergeQueueClosedWithoutMerge: append(slices.Clone(walk), MergeQueueClosedWithoutMerge),
	}
	allowed := map[MergeQueueState]string{
		MergeQueueWaiting:            "refreshing withdrawn",
		MergeQueueRefreshing:         "checking waiting sent_back withdrawn",
		MergeQueueChecking:           "to_open checks_pending review_pending waiting sent_back withdrawn",
		MergeQueueToOpen:             "to_open checks_pending review_pending waiting sent_back withdrawn",
		MergeQueueChecksPending:      "checks_pending review_pending merged closed_without_merge refreshing sent_back withdrawn",
		MergeQueueReviewPending:      "review_pending checks_pending merged closed_without_merge refreshing sent_back withdrawn",
		MergeQueueMerged:             "landed",
		MergeQueueClosedWithoutMerge: "sent_back landed withdrawn",
	}
	all := []MergeQueueState{MergeQueueWaiting, MergeQueueRefreshing, MergeQueueChecking, MergeQueueLanding,
		MergeQueueToOpen, MergeQueueChecksPending, MergeQueueReviewPending, MergeQueueMerged,
		MergeQueueClosedWithoutMerge, MergeQueueLanded, MergeQueueSentBack, MergeQueueWithdrawn}
	full := MergeQueuePullRequest{PRID: "1", PushedTip: "t", ApprovedWords: "go"}
	move := func(to MergeQueueState) MergeQueueMove {
		return MergeQueueMove{State: to, MergeCommit: "c", PullRequest: full}
	}
	q := openQueue(t, openQueueManager(t, t.TempDir(), nil), "alpha")
	n := 0
	for from, path := range reach {
		for _, to := range all {
			n++
			e, _, err := q.Add(prEntry(fmt.Sprintf("a%d", n), "t"))
			if err != nil {
				t.Fatal(err)
			}
			for _, st := range path {
				mustMove(t, q, e.ID, move(st))
			}
			_, err = q.Move(e.ID, move(to))
			if want := slices.Contains(strings.Fields(allowed[from]), string(to)); want != (err == nil) {
				t.Errorf("%s -> %s: allowed=%v, err=%v", from, to, want, err)
			}
		}
	}
}
