package evals

import (
	"os"
	"path/filepath"
	"testing"
)

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimeEvalRunClosedAlertCarriesItsCodeAndValues(t *testing.T) {
	dir := t.TempDir()
	r := NewRunner(dir)
	suite := saveSuite(t, r, &Suite{
		Name: "gone", Mode: ModeCapability, PassThreshold: 0.5,
		Cases: []Case{{Name: "a", Input: "ok", Expected: "ok", Grader: Grader{Type: GraderStringMatch, Strict: true}}},
	})
	saveCutOff(t, r, suite, suiteFingerprint(suite), nil)
	if err := os.Remove(filepath.Join(r.SuitesDir(), "gone.yaml")); err != nil {
		t.Fatal(err)
	}
	restarted := NewRunner(dir)
	var alerts alertLog
	restarted.ResumeInterrupted(alerts.add)
	if len(alerts.titles) != 1 || alerts.titles[0] != "Evaluation run closed" || alerts.levels[0] != "evaluation_run_closed warn" {
		t.Fatalf("alerts = %v %v, want one evaluation_run_closed at warn", alerts.titles, alerts.levels)
	}
	closed, _ := restarted.LoadRun("cut-off")
	if len(alerts.args[0]) != 3 || alerts.args[0][0] != "cut-off" || alerts.args[0][1] != "gone" || alerts.args[0][2] == "" {
		t.Fatalf("args = %q, want the run, the suite and the load error", alerts.args[0])
	}
	if closed.Status != StatusClosed || closed.Reason != "suite not available after restart: "+alerts.args[0][2] {
		t.Fatalf("closed run = %q %q", closed.Status, closed.Reason)
	}
}
