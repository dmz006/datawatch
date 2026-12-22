package mergeshadow

// Source: docs/howto/merge-shadow.md, result 6 (leak).

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const noTargetReason = "not run: the project has no check-outgoing target"

func noTargetReplay() *Replay {
	r := matchedReplay("a", time.Now())
	r.Leak.ProjectCheckRan, r.Leak.ProjectCheckPassed, r.Leak.ProjectCheckOutput, r.Leak.PrivatePatterns = false, false, "", -1
	return r
}

func TestMergeDefaultBranchPushRowWithoutATargetIsNotCompared(t *testing.T) {
	r := noTargetReplay()
	got := rowOf(t, r, RowLeak)
	if got.Result != RowNotCompared || got.Detail != noTargetReason {
		t.Errorf("row = %+v, want not_compared %q", got, noTargetReason)
	}
	if v := r.Verdict(); v == VerdictMatch {
		t.Errorf("verdict = %q: a row that was not compared is not a match", v)
	}
}

func TestMergeDefaultBranchPushRowStillDiffersWithoutATarget(t *testing.T) {
	for name, c := range map[string]struct {
		why  string
		edit func(r *Replay)
	}{
		"secret found":    {"1 secret", func(r *Replay) { r.Leak.SecretFindings = 1 }},
		"scan not run":    {"secret scan", func(r *Replay) { r.Leak.SecretScanRan = false }},
		"refused":         {"address", func(r *Replay) { r.Leak.Refusal = "address found" }},
		"another ref too": {"refs/heads/other", func(r *Replay) { r.Daemon.Push[0].Ref = "refs/heads/other" }},
	} {
		r := noTargetReplay()
		c.edit(r)
		if got := rowOf(t, r, RowLeak); got.Result != RowDiffers || !strings.Contains(got.Detail, c.why) {
			t.Errorf("%s: row = %+v, want differs about %q", name, got, c.why)
		}
	}
}

func TestMergeDefaultBranchPushRowComparesWithTheStoredName(t *testing.T) {
	r := matchedReplay("a", time.Now())
	r.DefaultBranch, r.Daemon.Push[0].Ref = "master", "refs/heads/master"
	if got := rowOf(t, r, RowLeak); got.Result != RowMatch || !strings.HasPrefix(got.Detail, "only master,") {
		t.Errorf("row = %+v, want a match naming master", got)
	}
	r.Daemon.Push[0].Ref = "refs/heads/main"
	if got := rowOf(t, r, RowLeak); got.Result != RowDiffers || got.Detail != "the push list holds more than master: refs/heads/main" {
		t.Errorf("row = %+v, want main reported beside master", got)
	}
}

func TestMergeDefaultBranchStoredRecordWithoutTheFieldReadsAsMain(t *testing.T) {
	data, err := json.Marshal(matchedReplay("a", time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "default_branch") {
		t.Errorf("an empty default branch is stored: %s", data)
	}
	var old Replay
	if err := json.Unmarshal(data, &old); err != nil {
		t.Fatal(err)
	}
	if got := rowOf(t, &old, RowLeak); got.Result != RowMatch || !strings.HasPrefix(got.Detail, "only main,") {
		t.Errorf("row = %+v, want a match on main", got)
	}
}
