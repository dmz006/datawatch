package autonomous

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/pause"
)

// 02-F028 line 1, operator 2026-11-23: a pause holds every automated pass, including the repo CI watch judge.
// Stand-ins: repoCIJudgeFn for the judge session, repoCIRunsFn for the GitHub run read; no live run covers the judge while paused yet.
func TestRepoCIJudgeDoesNotRunWhileThePauseHoldsTheRepository(t *testing.T) {
	dir := t.TempDir()
	m, c, _ := newPollHarness(t, dir, RepoCIWatchConfig{
		Mode: "shadow", Repos: []string{dir}, PollSeconds: 60,
	})
	nc := &nowControl{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	c.now = func() time.Time { return nc.now }
	m.repoCIRunsFn = func(ctx context.Context, ownerRepo, sha string) ([]RepoCIWatchRun, error) {
		if sha != fakeHeadSHA {
			return []RepoCIWatchRun{}, nil
		}
		return []RepoCIWatchRun{finished(fakeRun(42, "CI"), "failure")}, nil
	}
	judgeCalls := 0
	m.repoCIJudgeFn = func(ctx context.Context, repoDir, label string) (GuardrailVerdict, error) {
		judgeCalls++
		return GuardrailVerdict{Outcome: "block", Category: "policy"}, nil
	}
	ps, err := pause.Open(filepath.Join(t.TempDir(), "pause.json"), false, func() time.Time { return time.Unix(0, 0) })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ps.Pause(pause.ScopeGlobal, "", "test pause", "operator"); err != nil {
		t.Fatal(err)
	}
	m.SetPauseGate(ps)

	c.repoCIWatchPass()
	if judgeCalls != 0 {
		t.Fatalf("judge ran %d times while the repository was paused", judgeCalls)
	}
	recs := m.ListRepoCIWatchRecords()
	if len(recs) != 1 || recs[0].Classification != "judging" || recs[0].JudgeVerdict != nil {
		t.Fatalf("paused record = %+v, want one record still judging with no verdict", recs)
	}
	if reason := m.pausedReasonFor(dir); !strings.Contains(reason, "test pause") {
		t.Fatalf("pause reason = %q, want it to name the pause", reason)
	}

	if _, err := ps.Resume(pause.ScopeGlobal, "", "operator", "done"); err != nil {
		t.Fatal(err)
	}
	nc.advance(61 * time.Second)
	c.repoCIWatchPass()
	if judgeCalls != 1 {
		t.Fatalf("after the resume the judge ran %d times, want exactly once", judgeCalls)
	}
	if recs = m.ListRepoCIWatchRecords(); recs[0].Classification != "policy" {
		t.Errorf("after the resume: class=%q, want policy", recs[0].Classification)
	}
}
