package session

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ruHead(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func ruBoot(t *testing.T, automaton, file string, arrived bool) (*rcpEnv, string) {
	t.Helper()
	dir := t.TempDir()
	gitRunT(t, dir, "init", "-q")
	gitRunT(t, dir, "config", "user.email", "t@t.test")
	gitRunT(t, dir, "config", "user.name", "t")
	gitRunT(t, dir, "commit", "-q", "--allow-empty", "-m", "base")

	b, fake, sess := rddSetup(t, rcpBusyPane, "")
	cur, _ := b.GetSession(sess.FullID)
	b.store.Mutate(func() {
		cur.OneShot, cur.Git, cur.ProjectDir = true, true, dir
		cur.PRDID, cur.ValidateCommands = automaton, []string{"true"}
		typed := time.Now().Add(-time.Minute)
		cur.TaskDeliveredAt = &typed
		cur.CreatedAt = time.Now().Add(-time.Minute)
		if arrived {
			now := time.Now()
			cur.TaskVerifiedAt, cur.TaskDeliveryUnverified = &now, false
		}
	})
	rcpAttach(t, b)
	rddResume(t, b)
	b.mu.Lock()
	delete(b.restartedAt, sess.FullID)
	b.mu.Unlock()
	if file != "" {
		if err := os.WriteFile(filepath.Join(dir, file), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tdrSetPane(fake, sess.TmuxSession, rcpDonePane)
	return &rcpEnv{m: b, fake: fake, sess: cur}, dir
}

func ruReap(e *rcpEnv, _ string) { e.m.ReapFinishedOneShots() }

func ruMonitorLine(e *rcpEnv, dir string) {
	var lastOutput, lastPrompt time.Time
	var pending []string
	e.m.processOutputLine(context.Background(), e.sess, NewProjectGit(dir), "DATAWATCH_COMPLETE: startup check finished",
		&lastOutput, &pending, &lastPrompt, func() *Tracker { return nil })
}

var ruRoutes = []struct {
	name      string
	automaton string
	run       func(*rcpEnv, string)
}{
	{"one-shot reaper", "", ruReap},
	{"monitor completion line", "p1", ruMonitorLine},
}

// Source: docs/howto/restart-with-work-running.md, "A worker a restart cut off": a task datawatch has not seen arrive is never counted done, also with the completion auto-commit on
func TestRestartUndeliveredAutoCommitNeverCompletes(t *testing.T) {
	folders := []struct{ name, file string }{
		{"clean tree", ""},
		{"only a harness file", ".mcp.json"},
	}
	for _, f := range folders {
		for _, r := range ruRoutes {
			t.Run(f.name+"/"+r.name, func(t *testing.T) {
				e, dir := ruBoot(t, r.automaton, f.file, false)
				before := ruHead(t, dir)
				r.run(e, dir)
				if s := e.snap(); s.State.IsTerminal() || !s.TaskDeliveryUnverified {
					t.Fatalf("state=%s unverified=%v, want still live and unverified", s.State, s.TaskDeliveryUnverified)
				}
				if ruHead(t, dir) != before {
					t.Fatal("the completion commit ran for a task that never arrived")
				}
				if err := e.m.SetState(e.sess.FullID, StateComplete); err != nil {
					t.Fatal(err)
				}
				if s := e.snap(); s.State != StateFailed || s.EndNote != refusedNote || !s.TaskDeliveryUnverified {
					t.Fatalf("state=%s note=%q unverified=%v, want refused", s.State, s.EndNote, s.TaskDeliveryUnverified)
				}
			})
		}
	}
}

// Source: docs/howto/restart-with-work-running.md, "A worker a restart cut off": the worker's finish signal, result and output, and its commit settle a task, after datawatch saw the task arrive
func TestRestartUndeliveredControlArrivedTaskIsCommittedAndComplete(t *testing.T) {
	for _, r := range ruRoutes {
		t.Run(r.name, func(t *testing.T) {
			e, dir := ruBoot(t, r.automaton, "report.md", true)
			before := ruHead(t, dir)
			r.run(e, dir)
			e.m.WaitBackground()
			if s := e.snap(); s.State != StateComplete {
				t.Fatalf("state = %s, want complete", s.State)
			}
			if ruHead(t, dir) == before {
				t.Fatal("no completion commit: the rows above would not exercise auto-commit")
			}
		})
	}
}

// Source: docs/howto/restart-with-work-running.md, "A worker a restart cut off": a task datawatch has not seen arrive is never counted done, and only your own word does
func TestRestartUndeliveredGoneTerminalIsNotComplete(t *testing.T) {
	e, _ := ruBoot(t, "p1", ".mcp.json", false)
	writeAgentLog(t, e.sess, "DATAWATCH_COMPLETE: startup check finished\n")
	if err := e.fake.KillSession(e.sess.TmuxSession); err != nil {
		t.Fatal(err)
	}
	e.m.FinaliseGoneSessions(time.Now())
	if s := e.snap(); s.State == StateComplete || !s.State.IsTerminal() || !s.TaskDeliveryUnverified {
		t.Fatalf("state=%s unverified=%v, want ended, not complete, and unverified", s.State, s.TaskDeliveryUnverified)
	}
}

// Source: docs/howto/restart-with-work-running.md, "A worker a restart cut off": a task datawatch has not seen arrive is never counted done, and only your own word does
func TestRestartUndeliveredStateWrites(t *testing.T) {
	cases := []struct {
		name  string
		write func(t *testing.T, e *rcpEnv)
		want  State
		note  string
	}{
		{"end run", func(t *testing.T, e *rcpEnv) {
			if e.m.endRun(e.sess.FullID, StateComplete, []string{"DATAWATCH_COMPLETE: done"}, EndReason{Caller: "test", Reason: "test"}) {
				t.Fatal("endRun ended the run")
			}
		}, "", ""},
		{"state set by the monitor", func(t *testing.T, e *rcpEnv) {
			if err := e.m.SetState(e.sess.FullID, StateComplete); err != nil {
				t.Fatal(err)
			}
		}, StateFailed, refusedNote},
		{"override by a named person", func(t *testing.T, e *rcpEnv) {
			if err := e.m.OverrideState(e.sess.FullID, StateComplete, "operator"); err != nil {
				t.Fatal(err)
			}
		}, StateComplete, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, _ := ruBoot(t, "p1", "", false)
			before := e.snap().State
			c.write(t, e)
			want := c.want
			if want == "" {
				want = before
			}
			s := e.snap()
			if s.State != want || !s.TaskDeliveryUnverified {
				t.Fatalf("state=%s unverified=%v, want %s and unverified", s.State, s.TaskDeliveryUnverified, want)
			}
			if c.note != "" && s.EndNote != c.note {
				t.Fatalf("note = %q, want %q", s.EndNote, c.note)
			}
		})
	}
}
