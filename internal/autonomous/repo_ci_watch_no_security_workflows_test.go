package autonomous

import (
	"context"
	"testing"
	"time"
)

type noSecurityWorkflowsRig struct {
	m  *Manager
	c  *Coordinator
	nc *nowControl
}

func newNoSecurityWorkflowsRig(t *testing.T, names []string) *noSecurityWorkflowsRig {
	t.Helper()
	dir := t.TempDir()
	m, c, _ := newPollHarness(t, dir, RepoCIWatchConfig{
		Mode: "shadow", Repos: []string{dir}, PollSeconds: 60, TagCount: ptrInt(0), SecurityWorkflows: names,
	})
	r := &noSecurityWorkflowsRig{m: m, c: c, nc: &nowControl{now: time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)}}
	c.now = func() time.Time { return r.nc.now }
	m.repoCIRunsFn = func(ctx context.Context, ownerRepo, sha string) ([]RepoCIWatchRun, error) {
		return []RepoCIWatchRun{
			finished(fakeRun(1, "CodeQL"), "failure"),
			finished(fakeRun(2, "secret-scan"), "success"),
		}, nil
	}
	m.repoCIJudgeFn = func(ctx context.Context, repoDir, label string) (GuardrailVerdict, error) {
		return GuardrailVerdict{Outcome: "fail", Category: "code"}, nil
	}
	return r
}

func (r *noSecurityWorkflowsRig) poll(t *testing.T) map[string]*RepoCIWatchRecord {
	t.Helper()
	r.c.repoCIWatchPass()
	r.nc.advance(61 * time.Second)
	recs := recordByRunID(t, r.m)
	if len(recs) != 2 {
		t.Fatalf("records = %d, want 2", len(recs))
	}
	return recs
}

func (r *noSecurityWorkflowsRig) setNames(names []string) {
	cfg := r.m.Config()
	cfg.Automation.RepoCIWatch.SecurityWorkflows = names
	r.m.SetConfig(cfg)
}

// Source: 02-design.md "Nothing in the pack names datawatch" (portability theme T04).
func TestRepoCIWatchUnsetSecurityWorkflowsNamesNone(t *testing.T) {
	if got := (RepoCIWatchConfig{}).EffectiveSecurityWorkflows(); len(got) != 0 {
		t.Errorf("unset security_workflows = %v, want none", got)
	}
	if got := DefaultRepoCIWatchConfig().SecurityWorkflows; len(got) != 0 {
		t.Errorf("default security_workflows = %v, want none", got)
	}
}

// Source: card ruling 1, the watch of other workflows is unchanged when no names are set.
func TestRepoCIWatchUnsetSecurityWorkflowsJudgesAFailedRun(t *testing.T) {
	recs := newNoSecurityWorkflowsRig(t, nil).poll(t)
	if got := recs["1"]; got.Status != "failing" || got.Classification != "code_or_test" {
		t.Errorf("failed CodeQL run = %s/%s, want failing/code_or_test", got.Status, got.Classification)
	}
}

// Source: card ruling 1, the security signal says none are named rather than reporting healthy.
func TestRepoCIWatchRecordsSayNoSecurityWorkflowsAreNamed(t *testing.T) {
	for name, names := range map[string][]string{"unset": nil, "explicit empty": {}} {
		t.Run(name, func(t *testing.T) {
			r := newNoSecurityWorkflowsRig(t, names)
			start := r.nc.now
			for pass := 1; pass <= 2; pass++ {
				for id, rec := range r.poll(t) {
					if len(rec.Notes) != 1 {
						t.Fatalf("pass %d run %s: notes = %+v, want exactly one", pass, id, rec.Notes)
					}
					n := rec.Notes[0]
					if n.Text != "No security workflows are named (autonomous.automation.repo_ci_watch.security_workflows): this run was not checked as a security run." {
						t.Errorf("pass %d run %s: note text = %q", pass, id, n.Text)
					}
					if n.Source != "repo_ci_watch" || !n.At.Equal(start) {
						t.Errorf("pass %d run %s: note source %q at %v, want repo_ci_watch at the first poll %v", pass, id, n.Source, n.At, start)
					}
				}
			}
		})
	}
}

// Source: card ruling 1, a set list behaves as before.
func TestRepoCIWatchNamedSecurityWorkflowsAddNoNote(t *testing.T) {
	recs := newNoSecurityWorkflowsRig(t, []string{"CodeQL"}).poll(t)
	if got := recs["1"]; got.Classification != "security" || len(got.Notes) != 0 {
		t.Errorf("failed CodeQL run = %s notes %+v, want security with no notes", got.Classification, got.Notes)
	}
	if got := recs["2"]; len(got.Notes) != 0 {
		t.Errorf("green run notes = %+v, want none", got.Notes)
	}
}

// Source: card ruling 1, the signal is about the list in effect at the poll.
func TestRepoCIWatchNamingASecurityWorkflowWithdrawsTheNote(t *testing.T) {
	r := newNoSecurityWorkflowsRig(t, nil)
	before := r.poll(t)
	if _, err := r.m.repoCIWatch.AppendNote(before["2"].Key(), "operator", "kept"); err != nil {
		t.Fatalf("AppendNote: %v", err)
	}
	r.setNames([]string{"CodeQL"})
	recs := r.poll(t)
	if got := recs["1"].Notes; len(got) != 0 {
		t.Errorf("failed run notes after naming = %+v, want none", got)
	}
	for _, when := range []string{"after naming", "one poll later"} {
		if got := recs["2"].Notes; len(got) != 1 || got[0].Text != "kept" {
			t.Fatalf("green run notes %s = %+v, want only the operator's note", when, got)
		}
		recs = r.poll(t)
	}
}

// Source: card ruling 2 and ruling 1, the security pass acts only on names that are set.
func TestSecurityFailurePassUnsetListAssessesNothing(t *testing.T) {
	h := newSecPassHarness(t, SecurityFailureModeOn, riskRegistryFixture)
	cfg := h.m.Config()
	cfg.Automation.RepoCIWatch.SecurityWorkflows = nil
	h.m.SetConfig(cfg)
	h.addRecord("security-scan")
	h.c.securityFailurePass()
	if rec := h.record(); rec.Security != nil {
		t.Errorf("a run was assessed with no security workflows named: %+v", rec.Security)
	}
	if logs, adv, alerts := h.counts(); logs != 0 || adv != 0 || alerts != 0 {
		t.Errorf("logs %d, lookups %d, alerts %d, want all 0", logs, adv, alerts)
	}
}
