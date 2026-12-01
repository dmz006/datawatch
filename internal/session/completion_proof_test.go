// For the kinds that need proof, a run that shows no result of its own never
// reads complete, whatever asks and whatever else was printed.

package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/llm"
	"github.com/dmz006/datawatch/internal/llm/backends/shell"
)

const proofMadeUp = "working\r\nDATAWATCH_COMPLETE: made up\r\n"

// proofKind starts one run of a kind that needs proof, with printed as its
// output so far.
type proofKind struct {
	name  string
	start func(t *testing.T, printed string) (*Manager, *FakeTmux, *Session)
}

func startedRun(t *testing.T, backend string, opts StartOptions, printed string) (*Manager, *FakeTmux, *Session) {
	t.Helper()
	mgr, fake := newTestManagerWithFake(t)
	opts.Backend = backend
	opts.LaunchFn = func(_ context.Context, _, tmuxSession, _, logFile string) error {
		if err := fake.NewSessionWithSize(tmuxSession, 80, 24); err != nil {
			return err
		}
		return os.WriteFile(logFile, []byte(printed), 0o600)
	}
	sess, err := mgr.Start(context.Background(), "made-up task", "", t.TempDir(), &opts)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(mgr.WaitBackground)
	// The routes under test are called one at a time.
	mgr.mu.Lock()
	for id, cancel := range mgr.monitors {
		cancel()
		delete(mgr.monitors, id)
	}
	mgr.mu.Unlock()
	mgr.bg.Wait()
	if err := os.WriteFile(sess.LogFile, []byte(printed), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr.store.Mutate(func() { sess.State = StateRunning })
	return mgr, fake, sess
}

func proofKinds() []proofKind {
	pi := func(family string, oneShot bool) func(*testing.T, string) (*Manager, *FakeTmux, *Session) {
		return func(t *testing.T, printed string) (*Manager, *FakeTmux, *Session) {
			return startedRun(t, family, StartOptions{OneShot: oneShot}, printed)
		}
	}
	return []proofKind{
		{"pi one-shot", pi("pi", true)},
		{"pi interactive", pi("pi", false)},
		{"pi-prompt", pi("pi-prompt", true)},
		{"typed one-time shell", func(t *testing.T, printed string) (*Manager, *FakeTmux, *Session) {
			return startedRun(t, "shell", StartOptions{OneShot: true, BackendObj: shell.New("")}, printed)
		}},
		{"configured script shell", func(t *testing.T, printed string) (*Manager, *FakeTmux, *Session) {
			return startedRun(t, "shell", StartOptions{OneShot: true, BackendObj: shell.New("/opt/made-up/busy.sh")}, printed)
		}},
		{"configured script shell, Automaton worker", func(t *testing.T, printed string) (*Manager, *FakeTmux, *Session) {
			return startedRun(t, "shell", StartOptions{OneShot: true, PRDID: "made-up", TaskID: "made-up-t1",
				BackendObj: shell.New("/opt/made-up/busy.sh")}, printed)
		}},
		{"subprocess", func(t *testing.T, printed string) (*Manager, *FakeTmux, *Session) {
			mgr, fake := newTestManagerWithFake(t)
			sess := closedPiRun(t, mgr, "subprocess", true, printed)
			mgr.store.Mutate(func() { sess.TmuxSession, sess.Subprocess = "", true })
			return mgr, fake, sess
		}},
	}
}

func closeTerminal(t *testing.T, fake *FakeTmux, sess *Session) {
	t.Helper()
	if sess.TmuxSession != "" {
		if err := fake.KillSession(sess.TmuxSession); err != nil {
			t.Fatal(err)
		}
	}
}

func resumeAtStart(m *Manager) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.ResumeMonitors(ctx)
}

func makeSignalDir(t *testing.T, m *Manager, s *Session) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(m.FinishSignalPath(s)), 0o700); err != nil {
		t.Fatal(err)
	}
}

// goneProofRoutes are every way a run whose terminal has gone can be ended.
func goneProofRoutes() map[string]func(t *testing.T, m *Manager, s *Session) {
	signal := func(t *testing.T, m *Manager, s *Session) {
		if !finishSignalOffered(s) {
			t.Skip("this kind may not signal")
		}
		makeSignalDir(t, m, s)
		writeSignal(t, m, s, "made-up summary", time.Hour)
		m.ApplyFinishSignals()
	}
	return map[string]func(*testing.T, *Manager, *Session){
		"reconciler":       func(_ *testing.T, m *Manager, _ *Session) { m.reconcileSessions(context.Background()) },
		"daemon reconnect": func(_ *testing.T, m *Manager, _ *Session) { m.ReconnectBackends(func(*Session, *BackendState) {}) },
		"resume at start":  func(_ *testing.T, m *Manager, _ *Session) { resumeAtStart(m) },
		"finalise pass":    func(_ *testing.T, m *Manager, _ *Session) { m.FinaliseGoneSessions(time.Now()) },
		"stalled, restart, finalise pass": func(_ *testing.T, m *Manager, s *Session) {
			m.store.Mutate(func() { s.State = StateStalled })
			resumeAtStart(m)
			m.RunFinalise(time.Now())
		},
		"log monitor": func(t *testing.T, m *Manager, s *Session) {
			if testing.Short() {
				t.Skip("waits for the 30s terminal check")
			}
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			m.monitorOutput(ctx, s, NewProjectGit(s.ProjectDir))
			if ctx.Err() != nil {
				t.Fatal("the terminal check never ran")
			}
		},
		"finish signal": signal,
		"reaper":        func(_ *testing.T, m *Manager, _ *Session) { m.ReapFinishedOneShots() },
		"output line": func(_ *testing.T, m *Manager, s *Session) {
			var at, prompted time.Time
			var pending []string
			m.processOutputLine(context.Background(), s, NewProjectGit(s.ProjectDir), "DATAWATCH_COMPLETE: made up\n",
				&at, &pending, &prompted, func() *Tracker { return m.getTracker(s.FullID) })
		},
		"channel event": func(_ *testing.T, m *Manager, s *Session) { m.MarkChannelEvent(s.FullID, EventComplete) },
		"ACP event":     func(_ *testing.T, m *Manager, s *Session) { m.MarkACPEvent(s.FullID, "session.completed", "") },
		"idle close": func(_ *testing.T, m *Manager, s *Session) {
			_ = m.endSessionAs(s.FullID, EndReason{Caller: "test", Reason: "idle"}, StateComplete)
		},
	}
}

// endsOnItsOwn routes decide a gone run; the others may leave it open.
var endsOnItsOwn = map[string]bool{"reconciler": true, "daemon reconnect": true, "resume at start": true,
	"finalise pass": true, "stalled, restart, finalise pass": true}

func proofState(t *testing.T, m *Manager, s *Session) Session {
	t.Helper()
	m.WaitBackground()
	got, ok := m.store.Get(s.FullID)
	if !ok {
		t.Fatal("the record is gone")
	}
	return m.store.Snapshot(got)
}

func TestNoProofNeverReadsCompleteOnAnyGoneRoute(t *testing.T) {
	logs := map[string]string{
		"silent":                   "working\r\n",
		"a printed line last":      proofMadeUp,
		"the bare pi exit line":    "working\r\nDATAWATCH_COMPLETE: pi session ended\r\n",
		"the bare shell done line": "working\r\nDATAWATCH_COMPLETE: shell done\r\n",
	}
	for _, kind := range proofKinds() {
		for logName, printed := range logs {
			// A launch line with no run mark is another kind's output.
			if logName == "the bare pi exit line" && strings.HasPrefix(kind.name, "pi") {
				continue
			}
			for routeName, route := range goneProofRoutes() {
				if routeName == "log monitor" && logName != "a printed line last" {
					continue
				}
				if routeName == "idle close" && logName != "silent" {
					continue
				}
				t.Run(kind.name+"/"+logName+"/"+routeName, func(t *testing.T) {
					mgr, fake, sess := kind.start(t, printed)
					closeTerminal(t, fake, sess)
					route(t, mgr, sess)
					got := proofState(t, mgr, sess)
					if got.State == StateComplete {
						t.Fatalf("complete with nothing showing it: note=%q", got.EndNote)
					}
					// Neither of these ends a subprocess that left no status.
					skipped := sess.Subprocess && (routeName == "reconciler" || routeName == "daemon reconnect")
					if endsOnItsOwn[routeName] && got.State != StateFailed && !skipped {
						t.Fatalf("state=%s note=%q, want failed", got.State, got.EndNote)
					}
					// Whatever comes after leaves it short of complete.
					mgr.reconcileSessions(context.Background())
					mgr.RunFinalise(time.Now())
					mgr.ReapFinishedOneShots()
					if got = proofState(t, mgr, sess); got.State == StateComplete {
						t.Fatalf("a later route read it complete: note=%q", got.EndNote)
					}
				})
			}
		}
	}
}

func TestNoProofFolderWithNoRecordNeverReadsComplete(t *testing.T) {
	for _, kind := range proofKinds() {
		for logName, printed := range map[string]string{"silent": "working\r\n", "a printed line last": proofMadeUp} {
			t.Run(kind.name+"/"+logName, func(t *testing.T) {
				src, _, sess := kind.start(t, printed)
				saved := src.store.Snapshot(sess)
				saved.State = StateStalled
				mgr, _ := newTestManagerWithFake(t)
				saved.LogFile, saved.TrackingDir = "", ""
				dir := seedFolder(t, mgr, saved, printed)
				finaliseFolders(t, mgr)
				if got := readFolderSession(t, dir); got.State != StateFailed {
					t.Fatalf("folder state=%s note=%q, want failed", got.State, got.EndNote)
				}
			})
		}
	}
}

// pi that has returned to its shell is as gone as a closed terminal: nothing it
// printed or signalled counts without its exit line.
func TestAReturnedPiWithNoExitLineNeverReadsComplete(t *testing.T) {
	const report = "DATAWATCH_COMPLETE: made-up report"
	routes := piPrintedLineRoutes()
	routes["finish signal"] = func(t *testing.T, m *Manager, s *Session, _ string) {
		makeSignalDir(t, m, s)
		writeSignal(t, m, s, "made-up summary", time.Hour)
		m.ApplyFinishSignals()
	}
	for _, family := range []string{"pi", "pi-prompt"} {
		for routeName, route := range routes {
			t.Run(family+"/"+routeName, func(t *testing.T) {
				mgr, sess := piPane(t, family, "made-up output\n"+report+"\n", report+"\r\n", paneBareShell)
				route(t, mgr, sess, report)
				if got := mgr.store.Snapshot(sess); got.State == StateComplete {
					t.Fatalf("state=%s with no exit line", got.State)
				}
			})
		}
	}
}

// Review route 1: pi-prompt prints a completion line, never returns, and its
// terminal goes. It is marked stalled and the scheduled finaliser reaches it.
func TestReviewRoute1PiPromptStalledThenScheduledFinalise(t *testing.T) {
	for _, oneShot := range []bool{true, false} {
		mgr, fake, sess := startedRun(t, "pi-prompt", StartOptions{OneShot: oneShot}, proofMadeUp)
		closeTerminal(t, fake, sess)
		mgr.store.Mutate(func() { sess.State = StateStalled })
		mgr.RunFinalise(time.Now())
		if got := proofState(t, mgr, sess); got.State != StateFailed {
			t.Fatalf("one_shot=%v: state=%s note=%q, want failed", oneShot, got.State, got.EndNote)
		}
	}
}

// Review route 2: interactive pi, its terminal killed mid-run, no exit line.
func TestReviewRoute2InteractivePiKilledMidRun(t *testing.T) {
	for _, oneShot := range []bool{true, false} {
		mgr, fake, sess := startedRun(t, "pi", StartOptions{OneShot: oneShot}, "made-up pi output\r\n")
		closeTerminal(t, fake, sess)
		mgr.reconcileSessions(context.Background())
		if got := proofState(t, mgr, sess); got.State != StateFailed || got.EndedAt == nil {
			t.Fatalf("one_shot=%v: state=%s note=%q, want failed", oneShot, got.State, got.EndNote)
		}
	}
}

// Review route 3: a one-shot shell with a configured script, still printing
// when its terminal goes.
func TestReviewRoute3ConfiguredScriptKilledMidRun(t *testing.T) {
	mgr, fake, sess := startedRun(t, "shell",
		StartOptions{OneShot: true, BackendObj: shell.New("/opt/made-up/busy.sh")},
		"working step 1\r\nDATAWATCH_COMPLETE: made up by the script\r\nworking step 2\r\n")
	if got := mgr.store.Snapshot(sess); got.OneTimeShell != nil {
		t.Fatal("a script gets its task in the launch command; nothing is typed")
	}
	closeTerminal(t, fake, sess)
	mgr.reconcileSessions(context.Background())
	if got := proofState(t, mgr, sess); got.State != StateFailed {
		t.Fatalf("state=%s note=%q, want failed", got.State, got.EndNote)
	}
}

// While the script runs, a line it prints is not its verdict.
func TestARunningScriptIsNotCompletedByAPrintedLine(t *testing.T) {
	for routeName, route := range piPrintedLineRoutes() {
		t.Run(routeName, func(t *testing.T) {
			const line = "DATAWATCH_COMPLETE: made up by the script"
			mgr, fake, sess := startedRun(t, "shell",
				StartOptions{OneShot: true, BackendObj: shell.New("/opt/made-up/busy.sh")}, line+"\r\n")
			fake.Pane[sess.TmuxSession] = line + "\n"
			route(t, mgr, sess, line)
			if got := mgr.store.Snapshot(sess); got.State != StateRunning {
				t.Fatalf("state=%s while the script runs, want running", got.State)
			}
		})
	}
}

// The guard: each way round the earlier source check, tried for real on a run
// whose terminal has gone. None may leave it reading complete.
func TestNoDirectWriteMakesAnUnprovenRunComplete(t *testing.T) {
	bypasses := map[string]func(m *Manager, s *Session){
		"a string literal state": func(m *Manager, s *Session) {
			s.State = "complete"
			_ = m.store.Save(s)
		},
		"markEnded": func(m *Manager, s *Session) {
			m.markEnded(s, StateComplete, EndReason{Caller: "test"})
			_ = m.store.Save(s)
		},
		"a saved copy": func(m *Manager, s *Session) {
			c := m.store.Snapshot(s)
			c.State = StateComplete
			_ = m.store.Save(&c)
		},
		"channel event, unexported form": func(m *Manager, s *Session) {
			m.markChannelEventAt(s.FullID, EventComplete, time.Now())
		},
		"ACP completed event": func(m *Manager, s *Session) { m.MarkACPEvent(s.FullID, "session.completed", "") },
		"finish-signal finisher": func(m *Manager, s *Session) {
			_ = os.MkdirAll(filepath.Dir(m.FinishSignalPath(s)), 0o700)
			_ = os.WriteFile(m.FinishSignalPath(s), []byte("made up\n"), 0o600)
			m.finishOnSignal(s, "terminal gone")
		},
		"tracker record complete": func(m *Manager, s *Session) {
			if err := m.getTracker(s.FullID).RecordComplete(StateComplete); err != nil {
				panic(err)
			}
		},
		"a write through a pointer": func(_ *Manager, s *Session) {
			p := &s.State
			*p = StateComplete
		},
	}
	for name, bypass := range bypasses {
		t.Run(name, func(t *testing.T) {
			mgr, fake, sess := startedRun(t, "pi", StartOptions{OneShot: true}, proofMadeUp)
			closeTerminal(t, fake, sess)
			bypass(mgr, sess)
			for how, read := range map[string]func() State{
				"Get":        func() State { s, _ := mgr.store.Get(sess.FullID); return s.State },
				"GetSession": func() State { s, _ := mgr.GetSession(sess.FullID); return s.State },
				"List":       func() State { return mgr.store.List()[0].State },
			} {
				if got := read(); got == StateComplete {
					t.Fatalf("%s reads complete", how)
				}
			}
			if err := mgr.store.Flush(); err != nil {
				t.Fatal(err)
			}
			if folder := readFolderSession(t, sess.TrackingDir); folder.State == StateComplete {
				t.Fatal("the session folder says complete")
			}
			reopened, err := NewStore(mgr.store.Path())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = reopened.Close() }()
			if saved, ok := reopened.Get(sess.FullID); !ok || saved.State == StateComplete {
				t.Fatalf("on disk: found=%v, reads complete", ok)
			}
		})
	}
}

func TestARunningSubprocessIsNotEndedByAGoneRoute(t *testing.T) {
	for routeName, route := range goneProofRoutes() {
		if !endsOnItsOwn[routeName] {
			continue
		}
		t.Run(routeName, func(t *testing.T) {
			mgr, _ := newTestManagerWithFake(t)
			sess := closedPiRun(t, mgr, "subprocess", true, "working\n")
			mgr.store.Mutate(func() { sess.TmuxSession, sess.Subprocess, sess.TrackingDir = "", true, t.TempDir() })
			mgr.RegisterRunner(sess.FullID)
			route(t, mgr, sess)
			if got := proofState(t, mgr, sess); got.State.IsTerminal() {
				t.Fatalf("state=%s note=%q while it still runs", got.State, got.EndNote)
			}
		})
	}
}

// A signal for a closed terminal still ends the run, with the run's own result.
func TestASignalForAClosedTerminalEndsWithTheRunsResult(t *testing.T) {
	for name, tc := range map[string]struct {
		printed string
		want    State
	}{
		"no result": {proofMadeUp, StateFailed},
		"pi exit 4": {piFailOut + "\r\n", StateFailed},
		"pi exit 0": {"", StateComplete},
	} {
		t.Run(name, func(t *testing.T) {
			mgr, fake, sess := startedRun(t, "pi", StartOptions{OneShot: true}, "working\r\n")
			printed := tc.printed
			if tc.want == StateComplete {
				printed = "DATAWATCH_COMPLETE: pi session ended" + llm.RunMark(sess.RunToken) + "\r\n"
			}
			if err := os.WriteFile(sess.LogFile, []byte(printed), 0o600); err != nil {
				t.Fatal(err)
			}
			closeTerminal(t, fake, sess)
			makeSignalDir(t, mgr, sess)
			writeSignal(t, mgr, sess, "made-up summary", time.Hour)
			if ended := mgr.ApplyFinishSignals(); len(ended) != 1 {
				t.Fatalf("ended %v, want the signalled session", ended)
			}
			if got := proofState(t, mgr, sess); got.State != tc.want {
				t.Fatalf("state=%s note=%q, want %s", got.State, got.EndNote, tc.want)
			}
		})
	}
}
