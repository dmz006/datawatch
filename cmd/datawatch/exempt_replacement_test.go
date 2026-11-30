package main

import (
	"strings"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

// A task with a stated reason for having no script passes without a checker
// only when its first and only worker changed nothing. A replacement worker
// that changes nothing may have found an earlier worker's files already there.
func TestExemptNoChangeNeedsACheckerAfterAReplacedWorker(t *testing.T) {
	const reason = "prose only"
	for name, task := range map[string]autonomouspkg.Task{
		"launch begun twice, as after a restart":  {VerificationScriptReason: reason, WorkerLaunches: 2},
		"launched before launches were counted":   {VerificationScriptReason: reason, WorkerLaunches: 1, AttemptsTotal: 2},
		"an earlier attempt of this task did run": {VerificationScriptReason: reason, WorkerLaunches: 1, PriorAttemptCount: 1},
	} {
		t.Run(name, func(t *testing.T) {
			_, pass, note := exemptNoChange(&task)
			if pass {
				t.Fatal("completed without a checker")
			}
			if !strings.Contains(note, reason) || !strings.Contains(note, "earlier worker") {
				t.Fatalf("the checker is not told why it judges: %q", note)
			}
		})
	}

	first := autonomouspkg.Task{VerificationScriptReason: reason, WorkerLaunches: 1, AttemptsTotal: 1}
	if v, pass, note := exemptNoChange(&first); !pass || !v.OK || note != "" {
		t.Fatalf("first and only worker: verdict=%+v pass=%v note=%q, want the exemption", v, pass, note)
	}
	// No reason: not exempt, replaced or not. The no-output failure stands.
	none := autonomouspkg.Task{WorkerLaunches: 2}
	if _, pass, note := exemptNoChange(&none); pass || note != "" {
		t.Fatalf("no reason: pass=%v note=%q", pass, note)
	}
}
