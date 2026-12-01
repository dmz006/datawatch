package main

import (
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

// A task that changed nothing by design gets no pass here. A record saved by an
// older version with such a pass, which ran no script and asked no checker,
// still does not read verified.
func TestExemptNoChangePassIsNotAPassedCheck(t *testing.T) {
	task := autonomouspkg.Task{VerificationScriptReason: "note only", WorkerLaunches: 1, AttemptsTotal: 1}
	if v, pass, _ := exemptNoChange(&task); pass || v.OK {
		t.Fatalf("passed without a checker: %+v pass=%v", v, pass)
	}
	// A record saved by an older version still carries the old pass.
	verdict := autonomouspkg.VerificationResult{OK: true, Summary: autonomouspkg.ExemptNoChangeSummaryPrefix + ` (no verification script; reason: "note only")`}
	task.Verification = &verdict
	if autonomouspkg.CheckPassed(&task) {
		t.Errorf("reads as checked: %q", verdict.Summary)
	}
}
