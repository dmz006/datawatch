package main

import (
	"os"
	"strings"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

// TestVerifierAcceptsExemptNote: a note task with an exemption reason and no
// verification script that changed nothing goes to the AI checker, which is
// told the reason; it is not passed without it. The same task without a reason
// is not handled, and neither is a task that has a script.
func TestVerifierAcceptsExemptNote(t *testing.T) {
	res, handled := verdictForExemptNoChange("prose only, reviewed by the verifier", "")
	if !handled {
		t.Fatal("note task with a reason: want handled verdict")
	}
	if res.OK {
		t.Fatalf("note task with a reason: want no pass without the checker, got %+v", res)
	}
	_, pass, note := exemptNoChange(&autonomouspkg.Task{VerificationScriptReason: "prose only, reviewed by the verifier"})
	if want := "prose only, reviewed by the verifier"; pass || !strings.Contains(note, want) {
		t.Errorf("pass=%v note %q should send the checker the reason %q", pass, note, want)
	}

	if _, handled := verdictForExemptNoChange("", ""); handled {
		t.Error("note task without a reason must not be handled (must still fail)")
	}
	if _, handled := verdictForExemptNoChange("   ", ""); handled {
		t.Error("blank reason must not be handled (must still fail)")
	}
	if _, handled := verdictForExemptNoChange("prose only", "go test ./..."); handled {
		t.Error("task with a verification script must not take the exemption")
	}
}

// TestNoChangeWithoutScriptNeedsAIChecker: a task that changed nothing and has
// no verification script is never passed without the AI checker: on its first
// worker, with a read-only report, and for a "nothing to document" claim.
// With a script, the script decides first.
func TestNoChangeWithoutScriptNeedsAIChecker(t *testing.T) {
	first := autonomouspkg.Task{VerificationScriptReason: "prose only", WorkerLaunches: 1, AttemptsTotal: 1}
	if v, pass, note := exemptNoChange(&first); pass || v.OK || !strings.Contains(note, "first worker") || !strings.Contains(note, "prose only") {
		t.Errorf("first worker: verdict=%+v pass=%v note=%q, want the checker told why", v, pass, note)
	}

	root := t.TempDir()
	const rel = ".datawatch/reports/r.md"
	writeReport(t, root, rel, "made-up finding: line 3 is wrong")
	ro := &autonomouspkg.Task{ReadOnly: true, ReportPath: rel}
	if n := checkerNoteForClaim(ro, root, true, rel, ""); !strings.Contains(n, rel) || !strings.Contains(n, "made-up finding: line 3 is wrong") || !strings.Contains(n, "ok=false") {
		t.Errorf("report without a script: checker note = %q", n)
	}
	if n := checkerNoteForClaim(ro, root, false, rel, ""); n != "" {
		t.Errorf("a missing report is no claim, the no-output failure stands: %q", n)
	}
	writeReport(t, root, rel, strings.Repeat("x", claimReportMaxBytes)+"TAIL")
	if n := checkerNoteForClaim(ro, root, true, rel, ""); strings.Contains(n, "TAIL") || !strings.Contains(n, "truncated") {
		t.Errorf("a long report is cut and says so")
	}

	docs := &autonomouspkg.Task{}
	if n := checkerNoteForClaim(docs, root, false, "", "made-up: nothing changed"); !strings.Contains(n, "nothing to document") || !strings.Contains(n, "made-up: nothing changed") || !strings.Contains(n, "ok=false") {
		t.Errorf("docs claim: checker note = %q", n)
	}
	if n := checkerNoteForClaim(docs, root, false, "", ""); n != "" {
		t.Errorf("no report and no claim: %q", n)
	}

	for _, task := range []*autonomouspkg.Task{
		{ReadOnly: true, ReportPath: rel, VerificationScript: "true"},
		{VerificationScript: "true"},
	} {
		if n := checkerNoteForClaim(task, root, true, rel, "made-up claim"); n != "" {
			t.Errorf("with a script the script decides: %q", n)
		}
	}
}

// The daemon's verifier is a closure no test can call, so its use of the
// decisions above is held to the source: no pass for a report or an exemption
// goes out before the AI checker when there is a claim.
func TestNoChangeCheckerWiring(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"claimNote := checkerNoteForClaim(task, taskDir, reportPresent, reportDeclared, autonomouspkg.NothingToDocumentClaim(ctx))",
		"handled && reportVerdict.OK && claimNote == \"\" {",
		"_, _, checkerNote := exemptNoChange(task)",
		"checkerNote = claimNote",
		"retryNote = checkerNote",
	} {
		if !strings.Contains(string(src), want) {
			t.Errorf("main.go verifier: missing %q", want)
		}
	}
	if strings.Contains(string(src), "return exempt, nil") {
		t.Error("main.go verifier returns the exemption without the AI checker")
	}
}
