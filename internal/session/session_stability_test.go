// What a session start, end or restart must not lose or leave out.

package session

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
)

// killWatch calls onKill just before the fake closes a pane.
type killWatch struct {
	*FakeTmux
	onKill func(name string)
}

func (k *killWatch) KillSession(name string) error {
	k.onKill(name)
	return k.FakeTmux.KillSession(name)
}

// savedState is the state of fullID in the session files as they are right
// now. It reads a copy and flushes nothing: what has only been queued for
// writing is not there.
func savedState(t *testing.T, mgr *Manager, fullID string) State {
	t.Helper()
	copyDir := t.TempDir()
	err := filepath.WalkDir(mgr.dataDir, func(p string, d fs.DirEntry, err error) error {
		rel, rerr := filepath.Rel(mgr.dataDir, p)
		if err != nil || rerr != nil || d.IsDir() || !strings.HasPrefix(rel, "sessions") ||
			strings.HasPrefix(rel, "sessions"+string(os.PathSeparator)) {
			return nil
		}
		raw, rerr := os.ReadFile(p)
		if rerr != nil {
			return nil // a temporary file already renamed away
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(copyDir, rel)), 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(copyDir, rel), raw, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	again, err := NewStore(filepath.Join(copyDir, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = again.Close() }()
	got, ok := again.Get(fullID)
	if !ok {
		return ""
	}
	return got.State
}

// holdWrites makes the store keep changes in memory until it is told to write.
func holdWrites(t *testing.T, mgr *Manager) {
	t.Helper()
	if err := mgr.store.Flush(); err != nil {
		t.Fatal(err)
	}
	mgr.store.SetFlushInterval(time.Hour)
}

func TestEndRecordIsSavedBeforeThePaneIsClosed(t *testing.T) {
	// Each end path closes the pane of the session it has just ended; want is
	// the state the files must hold at that moment.
	ends := map[string]struct {
		want State
		end  func(*testing.T, *Manager, *FakeTmux, *Session)
	}{
		"kill": {StateKilled, func(t *testing.T, m *Manager, _ *FakeTmux, s *Session) {
			_ = m.EndSession(s.FullID, EndReason{Caller: "test", Reason: "kill"})
		}},
		"launch drain": {StateKilled, func(t *testing.T, m *Manager, _ *FakeTmux, s *Session) {
			m.mu.Lock()
			if m.launching == nil {
				m.launching = map[string]context.CancelFunc{}
				m.launchSessions = map[string]*Session{}
			}
			m.launching[s.FullID] = func() {}
			m.launchSessions[s.FullID] = s
			m.mu.Unlock()
			m.DrainLaunches(0)
		}},
		"finished one-shot reaper": {StateComplete, func(t *testing.T, m *Manager, f *FakeTmux, s *Session) {
			m.store.Mutate(func() { s.OneShot, s.ProjectDir = true, t.TempDir() })
			holdWrites(t, m)
			f.mu.Lock()
			f.Pane[s.TmuxSession] = "worker output\n" + oneShotCompletionMarker + " job done\n"
			f.mu.Unlock()
			if got := m.ReapFinishedOneShots(); len(got) != 1 {
				t.Fatalf("reaped = %v", got)
			}
		}},
		"reconciler closes a finished one-shot's pane": {StateComplete, func(t *testing.T, m *Manager, f *FakeTmux, s *Session) {
			// Completed in memory by an earlier step, not yet written.
			m.store.Mutate(func() { s.OneShot, s.State = true, StateComplete })
			if err := m.store.Save(s); err != nil {
				t.Fatal(err)
			}
			f.mu.Lock()
			f.sessions[s.TmuxSession] = true
			f.mu.Unlock()
			m.reconcileSessions(t.Context())
			time.Sleep(900 * time.Millisecond) // it closes the pane a moment later
		}},
		"restart abort after the record was made live": {StateFailed, func(t *testing.T, m *Manager, _ *FakeTmux, s *Session) {
			m.abortLaunch(s, s.TmuxSession, "restart aborted: test")
		}},
	}
	for label, c := range ends {
		t.Run(label, func(t *testing.T) {
			mgr, f := newTestManagerWithFake(t)
			sess := addNamedHolder(t, mgr, f, "aa01", "worker", StateRunning, idlePane)
			holdWrites(t, mgr)
			var mu sync.Mutex
			var atClose []State
			mgr.tmux = &killWatch{FakeTmux: f, onKill: func(string) {
				st := savedState(t, mgr, sess.FullID)
				mu.Lock()
				atClose = append(atClose, st)
				mu.Unlock()
			}}
			c.end(t, mgr, f, sess)
			mu.Lock()
			defer mu.Unlock()
			if len(atClose) == 0 || atClose[0] != c.want {
				t.Fatalf("saved state when the pane was closed = %q, want %q", atClose, c.want)
			}
		})
	}
}

// A task session is recorded before its launch. A launch that fails must not
// leave that record "running" with no pane: the reconciler would then call it
// complete.
func TestAFailedTaskLaunchIsRecordedFailed(t *testing.T) {
	mgr, f := newTestManagerWithFake(t)
	var id string
	mgr.SetOnSessionCreated(func(s *Session) { id = s.FullID })
	var atClose State
	mgr.tmux = &killWatch{FakeTmux: f, onKill: func(string) {
		if id != "" {
			atClose = savedState(t, mgr, id)
		}
	}}
	stub := &claudeModelStubBackend{}
	_, err := mgr.Start(context.Background(), "task", "", t.TempDir(), &StartOptions{
		PRDID: "p1", TaskID: "t1", Model: "haiku", BackendObj: stub,
		LaunchFn: func(context.Context, string, string, string, string) error { return errors.New("launch refused") },
	})
	if err == nil || id == "" {
		t.Fatalf("setup: err=%v id=%q", err, id)
	}
	if atClose != StateFailed {
		t.Fatalf("saved state when the pane was closed = %q, want failed", atClose)
	}
	mgr.reconcileSessions(t.Context())
	got, ok := mgr.GetSession(id)
	if !ok || got.State != StateFailed {
		t.Fatalf("after a reconcile: %+v", got)
	}
}

type notices struct {
	got   []string
	codes []string
	args  [][]string
}

func watchNotices(t *testing.T, mgr *Manager) *notices {
	t.Helper()
	n := &notices{}
	mgr.SetSessionNoticeHook(func(note alertspkg.Notice) {
		title, body := note.Text()
		if note.Level() != alertspkg.LevelWarn {
			t.Errorf("notice level = %q, want warn", note.Level())
		}
		n.got = append(n.got, title+"\n"+body)
		n.codes = append(n.codes, note.Code())
		n.args = append(n.args, note.Args())
	})
	return n
}

// The daemon resumes sessions before anything can send a notice, and sends the
// one notice once it can.
func TestSessionsFoundDeadAtStartGiveOneNotice(t *testing.T) {
	mgr, f := newTestManagerWithFake(t)
	dead1 := addNamedHolder(t, mgr, f, "aa01", "one", StateRunning, idlePane)
	dead2 := addNamedHolder(t, mgr, f, "aa02", "two", StateWaitingInput, idlePane)
	alive := addNamedHolder(t, mgr, f, "aa03", "three", StateRateLimited, idlePane)
	f.mu.Lock()
	f.sessions[alive.TmuxSession] = true
	f.mu.Unlock()
	f.mu.Lock()
	delete(f.Pane, dead1.TmuxSession) // the fake counts a pane as a live session
	delete(f.Pane, dead2.TmuxSession)
	f.mu.Unlock()
	mgr.ResumeMonitors(t.Context())
	n := watchNotices(t, mgr)
	mgr.ReportBootEnded()
	mgr.ReportBootEnded()
	if len(n.got) != 1 {
		t.Fatalf("notices = %d, want 1: %q", len(n.got), n.got)
	}
	if n.codes[0] != "sessions_ended_at_start" || len(n.args[0]) != 2 || n.args[0][0] != "2" || strings.Count(n.args[0][1], "\n") != 1 {
		t.Fatalf("notice = code %q args %q, want sessions_ended_at_start with the count 2 and the two lines", n.codes[0], n.args[0])
	}
	if title, body, _ := alertspkg.Render(n.codes[0], n.args[0]); title+"\n"+body != n.got[0] {
		t.Fatalf("English = %q, want %q", title+"\n"+body, n.got[0])
	}
	for _, s := range []*Session{dead1, dead2} {
		if !strings.Contains(n.got[0], s.ID) {
			t.Errorf("notice does not name %s: %s", s.ID, n.got[0])
		}
	}
	if strings.Contains(n.got[0], alive.ID) {
		t.Errorf("notice names a live session: %s", n.got[0])
	}
}

func TestSilentRunningSessionGivesOneNotice(t *testing.T) {
	mgr, f := newTestManagerWithFake(t)
	quiet := addNamedHolder(t, mgr, f, "aa01", "quiet", StateRunning, idlePane)
	busy := addNamedHolder(t, mgr, f, "aa02", "busy", StateRunning, idlePane)
	waiting := addNamedHolder(t, mgr, f, "aa03", "waiting", StateWaitingInput, idlePane)
	now := time.Now()
	set := func(s *Session, at time.Time) { mgr.store.Mutate(func() { s.UpdatedAt = at }) }
	set(quiet, now.Add(-time.Hour))
	set(waiting, now.Add(-time.Hour))
	set(busy, now)
	n := watchNotices(t, mgr)
	mgr.CheckSilentSessions(now, 30*time.Minute)
	mgr.CheckSilentSessions(now.Add(time.Minute), 30*time.Minute)
	if len(n.got) != 1 || !strings.Contains(n.got[0], quiet.ID) ||
		strings.Contains(n.got[0], busy.ID) || strings.Contains(n.got[0], waiting.ID) {
		t.Fatalf("notices = %q, want one naming only %s", n.got, quiet.ID)
	}
	if n.codes[0] != "sessions_silent" || len(n.args[0]) != 3 || n.args[0][0] != "1" || n.args[0][1] != "30m0s" || !strings.Contains(n.args[0][2], quiet.ID) {
		t.Fatalf("notice = code %q args %q, want sessions_silent with 1, 30m0s and the line of %s", n.codes[0], n.args[0], quiet.ID)
	}
	if title, body, _ := alertspkg.Render(n.codes[0], n.args[0]); title+"\n"+body != n.got[0] {
		t.Fatalf("English = %q, want %q", title+"\n"+body, n.got[0])
	}
	// Active again, then silent again: a new silence, a new notice.
	set(quiet, now.Add(time.Minute))
	set(busy, now.Add(2*time.Hour))
	mgr.CheckSilentSessions(now.Add(2*time.Hour), 30*time.Minute)
	if len(n.got) != 2 {
		t.Fatalf("notices after a second silence = %d, want 2", len(n.got))
	}
}

func TestBothSessionStartCallbacksRunOnce(t *testing.T) {
	mgr := newTestManager(t)
	var first, second int
	mgr.AddOnSessionStart(func(*Session) { first++ })
	mgr.AddOnSessionStart(func(*Session) { second++ })
	mgr.notifySessionStart(&Session{ID: "aa01", FullID: "testhost-aa01"})
	if first != 1 || second != 1 {
		t.Fatalf("first ran %d times, second %d; want 1 and 1", first, second)
	}
}

// stdoutDuring returns what fn printed.
func stdoutDuring(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	out := make(chan string, 1)
	go func() { b, _ := io.ReadAll(r); out <- string(b) }()
	defer func() { os.Stdout = old }()
	fn()
	_ = w.Close()
	os.Stdout = old
	return <-out
}

func TestScheduleCommandTextStaysOutOfTheLog(t *testing.T) {
	mgr, f, sched := newNameSchedEnv(t)
	mgr.verbose = true
	var journal strings.Builder
	mgr.SetJournal(&journal)
	sess := addNamedHolder(t, mgr, f, "aa01", "worker", StateRunning, idlePane)
	const secret = "token-ZQX-do-not-log"
	timed, _ := sched.Add(sess.FullID, secret+" timed", time.Now().Add(-time.Minute), "")
	if _, err := sched.Add(sess.FullID, secret+" chained", time.Time{}, timed.ID); err != nil {
		t.Fatal(err)
	}
	logged := stdoutDuring(t, func() { mgr.processScheduledItems(t.Context()) })
	if len(typedInto(f, sess.TmuxSession)) == 0 {
		t.Fatal("nothing was typed, so this proves nothing")
	}
	if all := logged + journal.String(); strings.Contains(all, secret) {
		t.Fatalf("command text in the log:\n%s", all)
	}
}

// A shell command needs no model, even where the default backend is claude.
func TestSubprocessStartNeedsNoModel(t *testing.T) {
	mgr, _ := newTestManagerWithFake(t)
	stub := &claudeModelStubBackend{}
	sess, err := mgr.Start(context.Background(), "true", "", t.TempDir(), &StartOptions{
		Subprocess: true, BackendObj: stub, LaunchFn: stub.Launch,
	})
	if err != nil {
		t.Fatalf("a subprocess was refused: %v", err)
	}
	// A finished subprocess replaces its stored record, so read it again.
	state := func() State {
		got, _ := mgr.GetSession(sess.FullID)
		return mgr.store.Snapshot(got).State
	}
	deadline := time.Now().Add(5 * time.Second)
	for !state().IsTerminal() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	mgr.WaitBackground()
	if got := state(); got != StateComplete {
		t.Fatalf("state = %q, want complete", got)
	}
}

// Record dec30001 item 1: after the terminal server disappears and returns, the sessions that were
// running are marked ended with that reason, with one alert listing them, and none is run twice.
func TestSessionsThatLoseTheirTerminalsAreFailedAndListedOnce(t *testing.T) {
	mgr, f := newTestManagerWithFake(t)
	lost := []*Session{
		addNamedHolder(t, mgr, f, "aa01", "one", StateRunning, idlePane),
		addNamedHolder(t, mgr, f, "aa02", "two", StateWaitingInput, idlePane),
		addNamedHolder(t, mgr, f, "aa03", "three", StateRateLimited, idlePane),
		addNamedHolder(t, mgr, f, "aa04", "four", StateStalled, idlePane),
	}
	first := addNamedHolder(t, mgr, f, "aa05", "five", StateRunning, idlePane)
	n := watchNotices(t, mgr)
	lose := func(sessions ...*Session) {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, s := range sessions {
			delete(f.Pane, s.TmuxSession)
		}
	}
	lose(lost...)
	check := func(s *Session, state State) {
		t.Helper()
		cur, _ := mgr.GetSession(s.FullID)
		if got := mgr.store.Snapshot(cur); got.State != state || !got.TerminalLost {
			t.Errorf("%s: state=%s lost=%v note=%q, want %s", s.ID, got.State, got.TerminalLost, got.EndNote, state)
		}
	}
	// The stall watcher passes first and marks the shell stalled before the reconciler sees it.
	mgr.paneChildFn = func(string) bool { return false }
	mgr.store.Mutate(func() { lost[0].BackendFamily, lost[0].LastChannelEventAt = "shell", time.Now().Add(-time.Hour) })
	mgr.runChannelStateWatcherTick(time.Now(), 15*time.Second)
	if cur, _ := mgr.GetSession(lost[0].FullID); mgr.store.Snapshot(cur).State != StateStalled {
		t.Fatalf("the watcher did not mark it stalled: %s", mgr.store.Snapshot(cur).State)
	}
	mgr.reconcileSessions(t.Context())
	if len(n.got) != 1 || !strings.HasPrefix(n.got[0], "4 session(s) lost their terminal") {
		t.Fatalf("notices = %q, want one for the four", n.got)
	}
	if n.codes[0] != "sessions_lost_terminal" || len(n.args[0]) != 2 || n.args[0][0] != "4" {
		t.Fatalf("notice = code %q args %q, want sessions_lost_terminal with the count 4", n.codes[0], n.args[0])
	}
	if title, body, _ := alertspkg.Render(n.codes[0], n.args[0]); title+"\n"+body != n.got[0] {
		t.Fatalf("English = %q, want %q", title+"\n"+body, n.got[0])
	}
	for _, s := range lost {
		check(s, StateFailed)
		if !strings.Contains(n.got[0], s.ID) {
			t.Errorf("notice does not name %s: %s", s.ID, n.got[0])
		}
	}
	// Where the finaliser reaches one first, its documented end is killed.
	lose(first)
	mgr.RunFinalise(time.Now())
	mgr.reconcileSessions(t.Context())
	check(first, StateKilled)
	if len(n.got) != 2 || !strings.Contains(n.got[1], first.ID) {
		t.Fatalf("notices = %q, want a second naming %s", n.got, first.ID)
	}
	mgr.reconcileSessions(t.Context())
	mgr.RunFinalise(time.Now())
	if len(n.got) != 2 || f.Count("new") != 0 {
		t.Fatalf("a later pass said or started something: notices=%q sessions started=%d", n.got, f.Count("new"))
	}
}

// Defect e37f0001: a new session drew the short id of an earlier one, and Claude Code refused to
// start because the transcript named from that id existed.
func TestStartNeverReusesAnEarlierSessionID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	mgr, _ := newTestManagerWithFake(t)
	draw := drawSessionID
	t.Cleanup(func() { drawSessionID = draw })
	drawSessionID = func() (string, error) { return "fffe", nil }
	endTestSession(t, mgr, "fffe", StateComplete)
	if err := os.MkdirAll(filepath.Join(mgr.dataDir, "sessions", "testhost-ffff"), 0o700); err != nil {
		t.Fatal(err)
	}
	history := filepath.Join(home, ".claude", "projects", "-some-folder")
	if err := os.MkdirAll(history, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(history, claudeSessionUUID("testhost-0000")+".jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for range 2 {
		stub := &claudeModelStubBackend{}
		sess, err := mgr.Start(context.Background(), "", "", t.TempDir(), &StartOptions{
			Model: "haiku", BackendObj: stub, LaunchFn: stub.Launch,
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, sess.ID)
	}
	if !slices.Equal(ids, []string{"0001", "0002"}) {
		t.Fatalf("ids = %v, want the first two no earlier session held", ids)
	}
}

// sessions-deep-dive "A session whose terminal is lost": a terminal server that cannot be asked shows
// nothing, so no route ends a session; once it answers without the terminal, the session is lost.
func TestATerminalServerThatCannotBeAskedLosesNoSession(t *testing.T) {
	routes := map[string]func(t *testing.T, mgr *Manager){
		"reconciler": func(t *testing.T, mgr *Manager) { mgr.reconcileSessions(t.Context()) },
		"finaliser":  func(_ *testing.T, mgr *Manager) { mgr.RunFinalise(time.Now()) },
		"daemon reconnect": func(_ *testing.T, mgr *Manager) {
			mgr.ReconnectBackends(func(*Session, *BackendState) {})
		},
		"daemon start": func(t *testing.T, mgr *Manager) {
			ctx, cancel := context.WithCancel(t.Context())
			mgr.ResumeMonitors(ctx)
			cancel()
		},
		"pane monitor": func(t *testing.T, mgr *Manager) {
			if testing.Short() {
				t.Skip("waits for the 30s terminal check")
			}
			sess, _ := mgr.GetSession("testhost-aa01")
			ctx, cancel := context.WithCancel(t.Context())
			mgr.goBG(func() { mgr.monitorOutput(ctx, sess, NewProjectGit(sess.ProjectDir)) })
			time.Sleep(33 * time.Second)
			cancel()
		},
	}
	for name, route := range routes {
		t.Run(name, func(t *testing.T) {
			mgr, f := newTestManagerWithFake(t)
			sess := addNamedHolder(t, mgr, f, "aa01", "one", StateRunning, idlePane)
			dir := t.TempDir()
			mgr.store.Mutate(func() { sess.TrackingDir, sess.LogFile = dir, filepath.Join(dir, "output.log") })
			if err := os.WriteFile(sess.LogFile, []byte("made-up work\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			n := watchNotices(t, mgr)
			f.mu.Lock()
			f.ListSessionsErr = errors.New("tmux list-sessions: fork/exec /usr/bin/tmux: resource temporarily unavailable")
			f.Unanswerable = map[string]bool{sess.TmuxSession: true}
			f.mu.Unlock()
			route(t, mgr)
			mgr.WaitBackground()
			cur, _ := mgr.GetSession(sess.FullID)
			if got := mgr.store.Snapshot(cur); got.State.IsTerminal() || got.TerminalLost || got.LostInRestart || len(n.got) != 0 {
				t.Fatalf("ended without an answer: state=%s lost=%v note=%q notices=%q", got.State, got.TerminalLost, got.EndNote, n.got)
			}
			f.mu.Lock()
			f.ListSessionsErr, f.Unanswerable = nil, nil
			delete(f.Pane, sess.TmuxSession)
			f.mu.Unlock()
			mgr.reconcileSessions(t.Context())
			cur, _ = mgr.GetSession(sess.FullID)
			if got := mgr.store.Snapshot(cur); got.State != StateFailed || !got.TerminalLost {
				t.Fatalf("not lost once the server answered: state=%s lost=%v", got.State, got.TerminalLost)
			}
		})
	}
}
