package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/session"
)

// realDaemon is a real session manager on dir. admit and launch may block, which
// is where a restart then finds the first daemon.
type realDaemon struct {
	m        *session.Manager
	tmux     *session.FakeTmux
	e        *Executor
	j        *Journal
	launches *atomic.Int32
}

type boot struct {
	admit  session.StartAdmitFn
	launch session.LaunchFunc
}

func startReal(t *testing.T, dir string, launches *atomic.Int32, b boot) *realDaemon {
	t.Helper()
	m, err := session.NewManager("testhost", dir, "echo", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	m.SetWorkspaceRoot(os.TempDir())
	fake := m.WithFakeTmux()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(m.WaitBackground)
	t.Cleanup(cancel)
	m.SetLLMBackend("fake", func(ctx context.Context, task, tmuxSession, projectDir, logFile string) error {
		launches.Add(1)
		if b.launch != nil {
			return b.launch(ctx, task, tmuxSession, projectDir, logFile)
		}
		_ = fake.NewSessionWithSize(tmuxSession, 80, 24)
		_ = fake.PipeOutput(tmuxSession, "/dev/null")
		return nil
	})
	if b.admit != nil {
		m.SetStartAdmitter(b.admit)
	}
	m.ResumeMonitors(ctx)
	j, err := NewJournal(filepath.Join(dir, "pipelines.rec"), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	e := NewExecutor(NewManagerAdapter(m, "fake"), "fake")
	e.SetJournal(j)
	e.Resume()
	return &realDaemon{m: m, tmux: fake, e: e, j: j, launches: launches}
}

func startedOne(t *testing.T, d *realDaemon) (*Pipeline, *session.Session) {
	t.Helper()
	p := chain(t, "one", "two")
	if err := d.e.Start(p); err != nil {
		t.Fatal(err)
	}
	var id string
	waitFor(t, "the launch", func() bool { id = savedSession(d.j, p.ID, "t1"); return id != "" })
	sess, ok := d.m.GetSession(id)
	if !ok {
		t.Fatalf("no session %s", id)
	}
	return p, sess
}

func wantPausedForALostSession(t *testing.T, d *realDaemon, id, sessionID string) {
	t.Helper()
	time.Sleep(4500 * time.Millisecond)
	got := d.e.Get(id)
	if got == nil || got.State != StatePaused {
		t.Fatalf("not paused: %+v", got)
	}
	if !strings.Contains(got.Error, sessionID) || !strings.Contains(got.Error, "restart") || !strings.Contains(got.Error, "repeat") {
		t.Fatalf("reason %q", got.Error)
	}
	if rs := d.j.Records(); len(rs) != 1 || rs[0].EndedAt != nil {
		t.Fatalf("records=%+v", rs)
	}
}

func TestARestartPausesAPipelineWhoseTaskSessionDiedInIt(t *testing.T) {
	dir, n := t.TempDir(), &atomic.Int32{}
	first := startReal(t, dir, n, boot{})
	p, sess := startedOne(t, first)
	if err := first.m.SaveSession(sess); err != nil {
		t.Fatal(err)
	}
	if err := first.m.Close(); err != nil {
		t.Fatal(err)
	}

	next := startReal(t, dir, n, boot{})
	wantPausedForALostSession(t, next, p.ID, sess.FullID)
	if n.Load() != 1 {
		t.Fatalf("launches: %d", n.Load())
	}
}

func TestSessionsKilledOnExitPauseThePipeline(t *testing.T) {
	dir, n := t.TempDir(), &atomic.Int32{}
	first := startReal(t, dir, n, boot{})
	p, sess := startedOne(t, first)
	if err := first.m.EndAllSessions(session.EndReason{Caller: "daemon.shutdown", Reason: "stopping", Restart: true}); err != nil {
		t.Fatal(err)
	}
	// The stopping daemon is still up for a few ticks.
	time.Sleep(4500 * time.Millisecond)
	if rs := first.j.Records(); rs[0].EndedAt != nil {
		t.Fatalf("ended by the stopping daemon: %+v", rs)
	}
	if err := first.m.Close(); err != nil {
		t.Fatal(err)
	}

	next := startReal(t, dir, n, boot{})
	wantPausedForALostSession(t, next, p.ID, sess.FullID)
	if n.Load() != 1 {
		t.Fatalf("launches: %d", n.Load())
	}
}

func TestATaskThatReportedItsResultKeepsItAcrossARestart(t *testing.T) {
	for _, c := range []struct {
		name   string
		report func(t *testing.T, d *realDaemon, s *session.Session)
		want   State
		n      int32
	}{
		{"the completion line is the last output", func(t *testing.T, _ *realDaemon, s *session.Session) {
			if err := os.WriteFile(s.LogFile, []byte("work\nDATAWATCH_COMPLETE: done\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, StateRunning, 2},
		{"it had ended as failed before the restart", func(t *testing.T, d *realDaemon, s *session.Session) {
			if err := d.m.EndSession(s.FullID, session.EndReason{Caller: "operator", Reason: "ended by hand"}); err != nil {
				t.Fatal(err)
			}
		}, StateFailed, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, n := t.TempDir(), &atomic.Int32{}
			first := startReal(t, dir, n, boot{})
			// Held in memory only, so the first daemon never acts on the report.
			p, sess := startedOne(t, first)
			first.e.SetJournal(nil)
			first.e.Get(p.ID).State = StatePaused
			time.Sleep(2500 * time.Millisecond)
			c.report(t, first, sess)
			if err := first.m.SaveSession(sess); err != nil {
				t.Fatal(err)
			}
			if err := first.m.Close(); err != nil {
				t.Fatal(err)
			}
			next := startReal(t, dir, n, boot{})
			time.Sleep(6500 * time.Millisecond)
			if got := next.e.Get(p.ID); got == nil || got.State != c.want {
				t.Fatalf("after the restart: %+v", got)
			}
			if n.Load() != c.n {
				t.Fatalf("launches: %d, want %d", n.Load(), c.n)
			}
		})
	}
}

func neverGrant(asked *atomic.Int32) session.StartAdmitFn {
	return func(context.Context, session.StartAdmission) (func(), func(string), error) {
		asked.Add(1)
		select {}
	}
}

func TestATaskWaitingForCapacityIsLaunchedOnceAfterARestart(t *testing.T) {
	dir, n, asked := t.TempDir(), &atomic.Int32{}, &atomic.Int32{}
	first := startReal(t, dir, n, boot{admit: neverGrant(asked)})
	p := chain(t, "one", "two")
	if err := first.e.Start(p); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the wait for capacity", func() bool { return asked.Load() == 1 })

	startReal(t, dir, n, boot{admit: neverGrant(asked)})
	waitFor(t, "the second wait", func() bool { return asked.Load() == 2 })
	third := startReal(t, dir, n, boot{})
	waitFor(t, "the launch", func() bool { return savedSession(third.j, p.ID, "t1") != "" })
	time.Sleep(4500 * time.Millisecond)
	if got := third.e.Get(p.ID); got == nil || got.State != StateRunning {
		t.Fatalf("after the restart: %+v", got)
	}
	if n.Load() != 1 {
		t.Fatalf("launches: %d", n.Load())
	}
}

// After the grant the launch may have happened, so the pipeline pauses.
func TestARestartBetweenTheCapacityGrantAndTheLaunchAnswerPauses(t *testing.T) {
	dir, n := t.TempDir(), &atomic.Int32{}
	grant := func(context.Context, session.StartAdmission) (func(), func(string), error) {
		return func() {}, func(string) {}, nil
	}
	first := startReal(t, dir, n, boot{admit: grant,
		launch: func(context.Context, string, string, string, string) error { select {} }})
	p := chain(t, "one", "two")
	if err := first.e.Start(p); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the launch to begin", func() bool { return n.Load() == 1 })

	next := startReal(t, dir, n, boot{admit: grant})
	time.Sleep(4500 * time.Millisecond)
	if got := next.e.Get(p.ID); got == nil || got.State != StatePaused || !strings.Contains(got.Error, "not known") {
		t.Fatalf("not paused: %+v", got)
	}
	if n.Load() != 1 {
		t.Fatalf("launches: %d", n.Load())
	}
}
