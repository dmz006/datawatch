package main

import (
	"fmt"
	"strings"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

func readOnlyReportScriptFailure(script, report, taskDir string, run func(script, dir string) (string, int, error)) (autonomouspkg.VerificationResult, bool) {
	if strings.TrimSpace(script) == "" {
		return autonomouspkg.VerificationResult{}, false
	}
	out, code, rerr := run(script, taskDir)
	if rerr == nil && code == 0 {
		return autonomouspkg.VerificationResult{}, false
	}
	msg := fmt.Sprintf("verifier: read-only report %s exists, but the task's verification script %q failed (exit %d)", report, script, code)
	issues := scriptFailureIssues(script, code, out)
	if rerr != nil {
		msg = fmt.Sprintf("verifier: read-only report %s exists, but the task's verification script %q could not run: %v", report, script, rerr)
		issues = []string{msg}
	}
	return autonomouspkg.VerificationResult{OK: false, Severity: "medium", Check: "verification_script", Summary: msg, Issues: issues, VerifiedAt: time.Now()}, true
}
