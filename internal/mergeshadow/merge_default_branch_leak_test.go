package mergeshadow

import (
	"testing"
	"time"
)

// Source: the writer card's done-when: a project check that ran and did not pass is DIFFERS, not not_compared.
func TestMergeDefaultBranchChecksThatRanAndFailedDiffer(t *testing.T) {
	r := matchedReplay("a", time.Now())
	r.Leak.ProjectCheckRan = true
	r.Leak.ProjectCheckPassed = false
	r.Leak.Refusal = ""
	if got := rowOf(t, r, RowLeak); got.Result != RowDiffers {
		t.Errorf("checks ran and did not pass: %+v, want differs", got)
	}
}
