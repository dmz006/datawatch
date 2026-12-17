package evals

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
)

type alertLog struct {
	titles, levels []string
	args           [][]string
}

func (a *alertLog) add(n alertspkg.Notice) {
	title, _ := n.Text()
	a.titles = append(a.titles, title)
	a.levels = append(a.levels, n.Code()+" "+string(n.Level()))
	a.args = append(a.args, n.Args())
}

func countLines(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "\n")
}

func saveSuite(t *testing.T, r *Runner, s *Suite) *Suite {
	t.Helper()
	if err := os.MkdirAll(r.SuitesDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := yaml.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.SuitesDir(), s.Name+".yaml"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := r.LoadSuite(s.Name)
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func saveCutOff(t *testing.T, r *Runner, s *Suite, fingerprint string, saved []CaseResult) {
	t.Helper()
	cut := &Run{
		ID: "cut-off", Suite: s.Name, Mode: s.Mode, StartedAt: time.Now().UTC(),
		Threshold: s.PassThreshold, Fingerprint: fingerprint, Status: StatusRunning,
		Progress: len(saved), Results: saved,
	}
	if err := r.persistRun(cut); err != nil {
		t.Fatal(err)
	}
}

func countingCase(name, file string) Case {
	return Case{Name: name, Grader: Grader{Type: GraderBinaryTest, Command: "echo " + name + " >> " + file}}
}

func TestAnEvalRunCutOffByARestartContinuesWithoutGradingACaseTwice(t *testing.T) {
	dir := t.TempDir()
	counter := filepath.Join(dir, "count")
	r := NewRunner(dir)
	suite := saveSuite(t, r, &Suite{
		Name: "restart-smoke", Mode: ModeCapability, PassThreshold: 0.5,
		Cases: []Case{
			countingCase("a", counter),
			{Name: "b", Input: "result: 7", Grader: Grader{Type: GraderRegexMatch, Pattern: `result:\s*\d+`}},
			countingCase("c", counter),
		},
	})
	if err := os.WriteFile(counter, []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	saveCutOff(t, r, suite, suiteFingerprint(suite),
		[]CaseResult{{Name: "a", Pass: true, Score: 1, Feedback: "saved before restart"}})

	restarted := NewRunner(dir)
	var alerts alertLog
	restarted.ResumeInterrupted(alerts.add)

	run, err := restarted.LoadRun("cut-off")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != StatusFinished || len(run.Results) != 3 {
		t.Fatalf("status %q with %d results, want finished with 3", run.Status, len(run.Results))
	}
	if run.Results[0].Feedback != "saved before restart" {
		t.Errorf("first case was graded again: %q", run.Results[0].Feedback)
	}
	if got := countLines(t, counter); got != 2 {
		t.Errorf("command ran %d times in total, want 2 (a before the restart, c once)", got)
	}
	if len(alerts.titles) != 0 {
		t.Errorf("a plain continuation should not alert: %v", alerts.titles)
	}
}

func TestAnEvalRunCutOffBeforeACommandCasePausesInsteadOfRepeating(t *testing.T) {
	dir := t.TempDir()
	counter := filepath.Join(dir, "count")
	r := NewRunner(dir)
	suite := saveSuite(t, r, &Suite{
		Name: "cmd", Mode: ModeCapability, PassThreshold: 0.5,
		Cases: []Case{
			{Name: "a", Input: "ok", Expected: "ok", Grader: Grader{Type: GraderStringMatch, Strict: true}},
			countingCase("run", counter),
		},
	})
	saveCutOff(t, r, suite, suiteFingerprint(suite), []CaseResult{{Name: "a", Pass: true, Score: 1}})

	restarted := NewRunner(dir)
	var alerts alertLog
	restarted.ResumeInterrupted(alerts.add)

	paused, err := restarted.LoadRun("cut-off")
	if err != nil {
		t.Fatal(err)
	}
	if paused.Status != StatusPaused || paused.Reason == "" {
		t.Fatalf("status %q reason %q, want paused with a reason", paused.Status, paused.Reason)
	}
	if got := countLines(t, counter); got != 0 {
		t.Fatalf("the command ran %d times, want 0", got)
	}
	if len(alerts.titles) != 1 || alerts.titles[0] != "Evaluation run paused" || alerts.levels[0] != "evaluation_run_paused warn" {
		t.Errorf("want one paused alert at warn, got %v %v", alerts.titles, alerts.levels)
	}
	if want := []string{"cut-off", "cmd", paused.Reason}; !reflect.DeepEqual(alerts.args[0], want) {
		t.Errorf("paused alert args = %q, want %q", alerts.args[0], want)
	}
	listed, err := restarted.ListRuns("cmd", 0)
	if err != nil || len(listed) != 1 || listed[0].Reason != paused.Reason {
		t.Errorf("the run list should show the paused run with its reason: %+v %v", listed, err)
	}

	fresh, err := restarted.Execute(suite)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Status != StatusFinished || fresh.ID == "cut-off" {
		t.Errorf("asking again should start a fresh finished run: %+v", fresh)
	}
	if got := countLines(t, counter); got != 1 {
		t.Errorf("the command ran %d times after the person asked again, want 1", got)
	}
	closed, _ := restarted.LoadRun("cut-off")
	if closed.Status != StatusClosed || closed.Reason != "replaced by a new run you asked for" {
		t.Errorf("paused run: status %q reason %q", closed.Status, closed.Reason)
	}
}

func TestAnEvalRunCutOffThenSuiteChangedRunsAgain(t *testing.T) {
	dir := t.TempDir()
	r := NewRunner(dir)
	suite := saveSuite(t, r, &Suite{
		Name: "s", Mode: ModeCapability, PassThreshold: 0.5,
		Cases: []Case{
			{Name: "a", Input: "hello world", Expected: "hello", Grader: Grader{Type: GraderStringMatch}},
			{Name: "b", Input: "x2", Expected: "x2", Grader: Grader{Type: GraderStringMatch, Strict: true}},
		},
	})
	saveCutOff(t, r, suite, "fingerprint-of-the-old-suite", nil)

	restarted := NewRunner(dir)
	var alerts alertLog
	restarted.ResumeInterrupted(alerts.add)

	old, _ := restarted.LoadRun("cut-off")
	if old.Status != StatusClosed || old.Reason != "ran again, suite changed" {
		t.Errorf("cut-off run: status %q reason %q", old.Status, old.Reason)
	}
	runs, _ := restarted.ListRuns("s", 0)
	var again *Run
	for _, run := range runs {
		if run.ID != "cut-off" {
			again = run
		}
	}
	if again == nil || !again.RanAgain || again.Status != StatusFinished || len(again.Results) != 2 {
		t.Fatalf("want a finished run marked as run again with 2 results, got %+v", again)
	}
	if len(alerts.titles) != 1 || alerts.titles[0] != "Evaluation run ran again" || alerts.levels[0] != "evaluation_run_ran_again warn" {
		t.Errorf("want one ran-again alert at warn, got %v %v", alerts.titles, alerts.levels)
	}
	if want := []string{"cut-off", "s", again.ID}; !reflect.DeepEqual(alerts.args[0], want) {
		t.Errorf("ran-again alert args = %q, want %q", alerts.args[0], want)
	}
}
