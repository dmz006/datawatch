// Source: docs/howto/failed-attempt-cost.md, "Reading the attempt record" (failed_check verification_script).
package main

import (
	"errors"
	"reflect"
	"testing"
)

func TestReadOnlyReportScriptFailure(t *testing.T) {
	for name, tc := range map[string]struct {
		script  string
		code    int
		err     error
		failed  bool
		summary string
		issues  []string
	}{
		"no script": {script: " ", code: 1},
		"passes":    {script: "check.sh"},
		"exits non-zero": {script: "check.sh", code: 2, failed: true,
			summary: `verifier: read-only report r.md exists, but the task's verification script "check.sh" failed (exit 2)`,
			issues:  []string{`verification script "check.sh" exited 2 (no new changes to verify after retry)`, "script output:\nboom"}},
		"cannot run": {script: "check.sh", code: -1, err: errors.New("no bash"), failed: true,
			summary: `verifier: read-only report r.md exists, but the task's verification script "check.sh" could not run: no bash`,
			issues:  []string{`verifier: read-only report r.md exists, but the task's verification script "check.sh" could not run: no bash`}},
		"error with exit 0": {script: "check.sh", err: errors.New("no bash"), failed: true,
			summary: `verifier: read-only report r.md exists, but the task's verification script "check.sh" could not run: no bash`,
			issues:  []string{`verifier: read-only report r.md exists, but the task's verification script "check.sh" could not run: no bash`}},
	} {
		ran := ""
		got, failed := readOnlyReportScriptFailure(tc.script, "r.md", "/dir", func(script, dir string) (string, int, error) {
			ran = script + " " + dir
			return "boom", tc.code, tc.err
		})
		if failed != tc.failed {
			t.Errorf("%s: failed = %v, want %v", name, failed, tc.failed)
			continue
		}
		if name != "no script" && ran != "check.sh /dir" {
			t.Errorf("%s: ran %q", name, ran)
		}
		if name == "no script" && ran != "" {
			t.Errorf("%s: ran %q", name, ran)
		}
		if !failed {
			continue
		}
		if got.OK || got.Severity != "medium" || got.Check != "verification_script" || got.VerifiedAt.IsZero() ||
			got.Summary != tc.summary || !reflect.DeepEqual(got.Issues, tc.issues) {
			t.Errorf("%s: verdict = %+v", name, got)
		}
	}
}
