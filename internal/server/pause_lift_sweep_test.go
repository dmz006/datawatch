// Source for every test here: docs/howto/pause-new-work.md, "When a pause lifts".

package server

import (
	"bytes"
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/pause"
)

const (
	plsRules   = "# Project\n\nBuild with go build ./... .\n"
	plsSection = "# Memory & Knowledge (datawatch)\n\nUse the memory tools first."
	plsInject  = plsRules + "\n" + plsSection + "\n"
	plsEdit    = plsRules + "\nTest with go test -race ./... .\n"
)

type plsLift struct{ done chan struct{} }

func (w plsLift) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("pause lifted:")) {
		select {
		case w.done <- struct{}{}:
		default:
		}
	}
	return len(p), nil
}

func (w plsLift) wait(t *testing.T) {
	t.Helper()
	select {
	case <-w.done:
	case <-time.After(20 * time.Second):
		t.Fatal("the resume ran no sweep")
	}
}

type plsRig struct {
	s    *Server
	ps   *pause.Store
	m    *autonomous.Manager
	qs   *autonomous.QuestionStore
	lift plsLift
}

func newPlsRig(t *testing.T) *plsRig {
	t.Helper()
	s, ps, _ := pauseServer(t)
	m, err := autonomous.NewManager(t.TempDir(), autonomous.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	m.SetDaemonRulesTextFn(func(string) []string { return []string{plsSection} })
	qs, err := autonomous.NewQuestionStore(filepath.Join(t.TempDir(), "questions.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	m.SetDecisionGate(qs, func() config.AutonomousQuestionsConfig { return config.AutonomousQuestionsConfig{} })
	m.SetPauseGate(ps)
	s.SetAutonomousAPI(newTestAPI(m))
	lift := plsLift{done: make(chan struct{}, 4)}
	log.SetOutput(lift)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &plsRig{s: s, ps: ps, m: m, qs: qs, lift: lift}
}

func plsGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *plsRig) hold(t *testing.T, dir, rules string) *autonomous.Task {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	plsGit(t, dir, "init", "-q")
	file := filepath.Join(dir, "AGENT.md")
	if err := os.WriteFile(file, []byte(plsRules), 0o644); err != nil {
		t.Fatal(err)
	}
	plsGit(t, dir, "add", "AGENT.md")
	plsGit(t, dir, "commit", "-q", "-m", "rules")
	base := plsGit(t, dir, "rev-parse", "HEAD")
	if err := os.WriteFile(file, []byte(rules), 0o644); err != nil {
		t.Fatal(err)
	}
	prd, err := r.m.CreatePRD("spec", dir, "opencode", "", autonomous.EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.m.Store().SetStories(prd.ID, []autonomous.Story{
		{Title: "Story", Tasks: []autonomous.Task{{Title: "Task", Spec: "do it"}}},
	}); err != nil {
		t.Fatal(err)
	}
	prd, _ = r.m.Store().GetPRD(prd.ID)
	task := &prd.Story[0].Tasks[0]
	q, err := r.qs.Raise(autonomous.Question{
		Label: autonomous.ProtectedPathsQuestionLabel, AskedBy: "autonomous", AskerKind: autonomous.QuestionAskerSystem,
		PRDID: prd.ID, TaskID: task.ID, Context: autonomous.QuestionContextTask, Text: "protected path changed",
		Default: "hold", Options: []autonomous.QuestionOption{
			{ID: autonomous.ProtectedPathsOptionApprove, Label: "Approve"},
			{ID: autonomous.ProtectedPathsOptionReject, Label: "Reject"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	r.m.Store().WithLock(func() {
		prd.Status, prd.BlockedReason = autonomous.PRDBlocked, "protected path held"
		task.Status = autonomous.TaskBlocked
		task.Error = "protected_path: AGENT.md"
		task.ProtectedPathHold = &autonomous.ProtectedPathHold{
			Paths: []string{"AGENT.md"}, Action: config.ProtectedPathsActionHold,
			QuestionID: q.ID, BaseCommit: base, Since: time.Now(),
		}
	})
	if err := r.m.Store().SavePRD(prd); err != nil {
		t.Fatal(err)
	}
	return task
}

func (r *plsRig) held(t *testing.T, id string) bool {
	t.Helper()
	tk, ok := r.m.Store().GetTask(id)
	if !ok {
		t.Fatalf("task %s gone", id)
	}
	var held bool
	r.m.Store().WithLock(func() { held = tk.Status == autonomous.TaskBlocked && tk.ProtectedPathHold != nil })
	return held
}

func (r *plsRig) pause(t *testing.T, scope pause.Scope, dir string) {
	t.Helper()
	if _, err := r.ps.Pause(scope, dir, "review", "operator"); err != nil {
		t.Fatal(err)
	}
}

func (r *plsRig) resume(t *testing.T, body string) pauseResponse {
	t.Helper()
	rr := pauseDo(r.s, "POST", "/api/pause/resume", body, nil)
	if rr.Code != 200 {
		t.Fatalf("resume: %d %s", rr.Code, rr.Body.String())
	}
	return pauseSnap(t, rr)
}

func TestPauseLiftSweepsThroughTheResumeRoute(t *testing.T) {
	r := newPlsRig(t)
	project := t.TempDir()
	r.pause(t, pause.ScopeProject, project)
	falseHold := r.hold(t, filepath.Join(project, "a"), plsInject)
	trueHold := r.hold(t, filepath.Join(project, "b"), plsEdit)
	if got := r.m.ReleaseFalseProtectedPathHolds(context.Background()); len(got) != 0 {
		t.Fatalf("released during the pause: %v", got)
	}

	r.resume(t, `{"scope":"project","project":"`+project+`"}`)
	r.lift.wait(t)

	if r.held(t, falseHold.ID) {
		t.Error("the false hold survived the resume")
	}
	if !r.held(t, trueHold.ID) {
		t.Error("the true hold was released")
	}
}

func TestPauseLiftSweepsLeavesAProjectStillPaused(t *testing.T) {
	r := newPlsRig(t)
	paused, open := t.TempDir(), t.TempDir()
	r.pause(t, pause.ScopeProject, paused)
	r.pause(t, pause.ScopeGlobal, "")
	stays := r.hold(t, paused, plsInject)
	goes := r.hold(t, open, plsInject)

	r.resume(t, `{"scope":"global"}`)
	r.lift.wait(t)

	if r.held(t, goes.ID) {
		t.Error("the unpaused project's false hold survived the daemon resume")
	}
	if !r.held(t, stays.ID) {
		t.Error("a project that is still paused was swept")
	}
}

type plsSweepCounter struct {
	AutonomousAPI
	n int
}

func (c *plsSweepCounter) SweepAfterPauseLift() { c.n++ }

func TestPauseLiftSweepsOncePerLiftAndNotWithoutOne(t *testing.T) {
	s, ps, _ := pauseServer(t)
	c := &plsSweepCounter{}
	s.autonomousMgr = c
	r := &plsRig{s: s, ps: ps}

	r.resume(t, `{"scope":"global"}`)
	if c.n != 0 {
		t.Fatalf("swept %d times with nothing paused", c.n)
	}
	r.pause(t, pause.ScopeGlobal, "")
	r.pause(t, pause.ScopeProject, "/work/web")
	if rr := pauseDo(s, "POST", "/api/pause/resume", `{"all":true}`, []string{"pause:write"}); rr.Code != 403 || c.n != 0 {
		t.Fatalf("refused resume: code %d, swept %d times", rr.Code, c.n)
	}
	if out := r.resume(t, `{"all":true}`); out.Cleared != 2 || c.n != 1 {
		t.Fatalf("cleared %d, swept %d times; want 2 and 1", out.Cleared, c.n)
	}
}

// Source: docs/howto/pause-new-work.md, "When a pause lifts": every resume that clears a pause, from any surface, runs the check again.
func TestPauseLiftSweepsOnTheOpsRouteWithoutARequest(t *testing.T) {
	r := newPlsRig(t)
	project := t.TempDir()
	r.pause(t, pause.ScopeProject, project)
	falseHold := r.hold(t, filepath.Join(project, "a"), plsInject)
	if _, err := r.s.pauseResume(context.Background(), nil, pauseRequest{Scope: "project", Project: project}); err != nil {
		t.Fatal(err)
	}
	r.lift.wait(t)
	if r.held(t, falseHold.ID) {
		t.Error("the false hold survived the ops-route resume")
	}
}
