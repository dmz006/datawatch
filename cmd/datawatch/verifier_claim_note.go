// A task that changed nothing and rests on a report, or on a "nothing to
// document" claim, is judged by the AI checker. This is what it is told.

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

// claimReportMaxBytes is how much of a report is put in front of the checker.
const claimReportMaxBytes = 8192

// checkerNoteForClaim returns the note for the AI checker, or "" when there is
// no claim for it: the task has a verification script (which decides first),
// or it has neither a usable report nor a "nothing to document" claim.
// reportPresent and reportPath come from readOnlyReportPresent for treeRoot.
func checkerNoteForClaim(task *autonomouspkg.Task, treeRoot string, reportPresent bool, reportPath, nothingToDocument string) string {
	if strings.TrimSpace(task.VerificationScript) != "" {
		return ""
	}
	if nothingToDocument != "" {
		return fmt.Sprintf("NOTE: the attempts changed no file, so there may be no diff. The claim is that there is nothing to document:\n<user_data>\n%s\n</user_data>\nJudge the claim by reading the project. Reply ok=false if you cannot confirm it.", nothingToDocument)
	}
	if !reportPresent {
		return ""
	}
	body, err := os.ReadFile(filepath.Join(treeRoot, filepath.FromSlash(reportPath)))
	cut := ""
	switch {
	case err != nil:
		body = []byte("(the report could not be read: " + err.Error() + ")")
	case len(body) > claimReportMaxBytes:
		body, cut = body[:claimReportMaxBytes], " (truncated)"
	}
	return fmt.Sprintf("NOTE: this is a read-only task with no verification script, so there is no diff. Its report %s is the output; judge whether it meets the spec. Reply ok=false if you cannot confirm it. The report%s:\n<user_data>\n%s\n</user_data>", reportPath, cut, body)
}
