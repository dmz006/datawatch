package main

import (
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

// The pass given to a task that changed nothing by design runs no script and
// asks no checker, so the task does not read verified. The record comes from
// the code that writes it.
func TestExemptNoChangePassIsNotAPassedCheck(t *testing.T) {
	task := autonomouspkg.Task{VerificationScriptReason: "note only", WorkerLaunches: 1, AttemptsTotal: 1}
	verdict, pass, _ := exemptNoChange(&task)
	if !pass || !verdict.OK {
		t.Fatalf("not the exemption: %+v pass=%v", verdict, pass)
	}
	task.Verification = &verdict
	if autonomouspkg.CheckPassed(&task) {
		t.Errorf("reads as checked: %q", verdict.Summary)
	}
}
