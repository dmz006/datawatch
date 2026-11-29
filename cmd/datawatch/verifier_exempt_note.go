package main

import (
	"fmt"
	"strings"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

// exemptNoChange decides a task that changed nothing and has a stated reason
// for having no script. With pass the verdict stands. A non-empty checkerNote
// means the AI checker judges the task instead, and is told why. With neither,
// the task is not exempt.
func exemptNoChange(task *autonomouspkg.Task) (verdict autonomouspkg.VerificationResult, pass bool, checkerNote string) {
	verdict, pass = verdictForExemptNoChange(task.VerificationScriptReason, task.VerificationScript)
	if !pass || !task.HadEarlierWorker() {
		return verdict, pass, ""
	}
	return autonomouspkg.VerificationResult{}, false, fmt.Sprintf("NOTE: the latest attempt changed no file, so there may be no diff. The task has no verification script (stated reason: %q) and an earlier worker was started for it, so its work may already be in the project without showing as a change. Judge whether the spec is met by reading the project, not by the diff. Reply ok=false if you cannot confirm it.", strings.TrimSpace(task.VerificationScriptReason))
}

// verdictForExemptNoChange handles a task that changed nothing by design: a
// note-style task carries a VerificationScriptReason (the B124 exemption) and
// has no VerificationScript. The caller only reaches it when the diff is empty
// and no files were added, so an empty diff is the expected outcome, not a
// failure. handled is true, with an OK verdict whose summary quotes the reason,
// only when reason is non-blank and script is blank. Otherwise handled is false
// and the caller falls through to its existing no-output failure.
func verdictForExemptNoChange(reason, script string) (autonomouspkg.VerificationResult, bool) {
	reason = strings.TrimSpace(reason)
	if reason == "" || strings.TrimSpace(script) != "" {
		return autonomouspkg.VerificationResult{}, false
	}
	return autonomouspkg.VerificationResult{
		OK:         true,
		Severity:   "low",
		Summary:    fmt.Sprintf(autonomouspkg.ExemptNoChangeSummaryPrefix+" (no verification script; reason: %q)", reason),
		VerifiedAt: time.Now(),
	}, true
}
