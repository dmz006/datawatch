package main

import (
	"fmt"
	"strings"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

// exemptNoChange handles a task that changed nothing and has a stated reason
// for having no script. The AI checker judges it, on the first worker too:
// pass is never true. A non-empty checkerNote is what the checker is told; with
// none the task is not of this kind and the no-output failure stands.
func exemptNoChange(task *autonomouspkg.Task) (verdict autonomouspkg.VerificationResult, pass bool, checkerNote string) {
	if _, handled := verdictForExemptNoChange(task.VerificationScriptReason, task.VerificationScript); !handled {
		return verdict, false, ""
	}
	why := "this is the first worker started for it"
	if task.HadEarlierWorker() {
		why = "an earlier worker was started for it, so its work may already be in the project without showing as a change"
	}
	return verdict, false, fmt.Sprintf("NOTE: the latest attempt changed no file, so there may be no diff. The task has no verification script (stated reason: %q) and %s. Judge whether the spec is met by reading the project, not by the diff. Reply ok=false if you cannot confirm it.", strings.TrimSpace(task.VerificationScriptReason), why)
}

// verdictForExemptNoChange reports whether a task is note-style: it carries a
// VerificationScriptReason (the B124 exemption from having a script) and no
// VerificationScript. The caller only reaches it when the diff is empty and no
// files were added. The verdict is always empty and not OK: the exemption is
// from the script, not from being checked.
func verdictForExemptNoChange(reason, script string) (autonomouspkg.VerificationResult, bool) {
	handled := strings.TrimSpace(reason) != "" && strings.TrimSpace(script) == ""
	return autonomouspkg.VerificationResult{}, handled
}
