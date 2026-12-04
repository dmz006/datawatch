package pipeline

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/session"
)

// world is what outlives a restart: the sessions and what was launched.
type world struct {
	mu       sync.Mutex
	launches []string
	states   map[string]string
}

func (w *world) set(id, state string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.states[id] = state
}

func (w *world) launched() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.launches...)
}

// daemon is one daemon's view of the world. Once dead, it changes nothing: a
// launch hangs and every session reads as running.
type daemon struct {
	w    *world
	hang bool  // a launch never answers
	err  error // a launch answers this error

	mu   sync.Mutex
	dead bool
}

func (d *daemon) kill() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dead = true
}

func (d *daemon) isDead() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dead
}

func (d *daemon) StartSession(task, _, _ string) (string, error) {
	if d.isDead() {
		select {}
	}
	d.w.mu.Lock()
	d.w.launches = append(d.w.launches, task)
	d.w.mu.Unlock()
	if d.hang {
		select {}
	}
	if d.err != nil {
		return "", d.err
	}
	d.w.set("sess-"+task, "running")
	return "sess-" + task, nil
}

func (d *daemon) GetSessionState(id string) string {
	if d.isDead() {
		return "running"
	}
	d.w.mu.Lock()
	defer d.w.mu.Unlock()
	if s, ok := d.w.states[id]; ok {
		return s
	}
	return "unknown"
}

func startDaemon(t *testing.T, path string, d *daemon) (*Executor, *Journal) {
	t.Helper()
	j, err := NewJournal(path, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	e := NewExecutor(d, "shell")
	e.SetJournal(j)
	e.Resume()
	return e, j
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func chain(t *testing.T, titles ...string) *Pipeline {
	t.Helper()
	p, err := NewPipeline("a chain", t.TempDir(), ParsePipelineSpec(strings.Join(titles, " -> ")), 1)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// savedSession is the session a restart would find saved for a task, once no
// launch is saved as unanswered.
func savedSession(j *Journal, id, task string) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	run, ok := j.work[id]
	if !ok || run.Launching != "" {
		return ""
	}
	p := &Pipeline{}
	if err := json.Unmarshal(run.Pipeline, p); err != nil {
		return ""
	}
	return p.TaskByID(task).SessionID
}

func ended(j *Journal, state State) func() bool {
	return func() bool {
		rs := j.Records()
		return len(rs) == 1 && rs[0].EndedAt != nil && rs[0].State == state && !rs[0].Interrupted
	}
}

func TestARestartResumesAPipelineWithoutLaunchingATaskTwice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipelines.rec")
	w := &world{states: map[string]string{}}
	first := &daemon{w: w}
	e, j := startDaemon(t, path, first)
	p := chain(t, "one", "two", "three")
	if err := e.Start(p); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first launch", func() bool { return savedSession(j, p.ID, "t1") != "" })
	w.set("sess-one", "complete")
	waitFor(t, "the second launch", func() bool { return savedSession(j, p.ID, "t2") != "" })
	first.kill()

	// The second task's session is still alive.
	next, nj := startDaemon(t, path, &daemon{w: w})
	got := next.Get(p.ID)
	if got == nil {
		t.Fatal("the pipeline was not resumed")
	}
	if rs := nj.Records(); len(rs) != 1 || rs[0].Interrupted || rs[0].State != StateRunning {
		t.Fatalf("records=%+v", rs)
	}
	if s := savedSession(nj, p.ID, "t2"); s != "sess-two" {
		t.Fatalf("task two is not reconnected to its session: %q", s)
	}
	time.Sleep(2500 * time.Millisecond)
	if l := w.launched(); !slices.Equal(l, []string{"one", "two"}) {
		t.Fatalf("launches with task two alive: %v", l)
	}
	w.set("sess-two", "complete")
	waitFor(t, "the third launch", func() bool { return len(w.launched()) == 3 })
	w.set("sess-three", "complete")
	waitFor(t, "the end", ended(nj, StateCompleted))
	if l := w.launched(); !slices.Equal(l, []string{"one", "two", "three"}) {
		t.Fatalf("launches: %v", l)
	}
	if data, _ := os.ReadFile(path + ".work"); strings.Contains(string(data), "three") {
		t.Fatalf("an ended pipeline's tasks are still kept: %s", data)
	}
}

func TestARestartPausesAPipelineWhoseLaunchOutcomeIsNotKnown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipelines.rec")
	w := &world{states: map[string]string{}}
	first := &daemon{w: w, hang: true}
	e, _ := startDaemon(t, path, first)
	p := chain(t, "one", "two")
	if err := e.Start(p); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the launch to begin", func() bool { return len(w.launched()) == 1 })
	first.kill()

	for restart := 1; restart <= 2; restart++ {
		next, nj := startDaemon(t, path, &daemon{w: w})
		got := next.Get(p.ID)
		if got == nil || got.State != StatePaused {
			t.Fatalf("restart %d: not paused: %+v", restart, got)
		}
		if !strings.Contains(got.Error, "task t1") || !strings.Contains(got.Error, "not known") {
			t.Fatalf("restart %d: reason %q", restart, got.Error)
		}
		if !strings.Contains(NewRouterAdapter(next).GetStatus(p.ID), got.Error) {
			t.Fatalf("restart %d: the status does not say why: %s", restart, NewRouterAdapter(next).GetStatus(p.ID))
		}
		if rs := nj.Records(); len(rs) != 1 || !rs[0].Interrupted || rs[0].EndedAt != nil {
			t.Fatalf("restart %d: records=%+v", restart, rs)
		}
		time.Sleep(2500 * time.Millisecond)
		if l := w.launched(); len(l) != 1 {
			t.Fatalf("restart %d: launched again: %v", restart, l)
		}
		if restart == 2 {
			if err := next.Cancel(p.ID); err != nil {
				t.Fatal(err)
			}
			if !ended(nj, StateCancelled)() {
				t.Fatalf("a cancelled pause: %+v", nj.Records())
			}
		}
	}
	last, _ := startDaemon(t, path, &daemon{w: w})
	if len(last.List()) != 0 {
		t.Fatal("a cancelled pipeline came back")
	}
}

func TestARestartPausesAPipelineWhoseTaskSessionHasNoRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipelines.rec")
	w := &world{states: map[string]string{}}
	first := &daemon{w: w}
	e, j := startDaemon(t, path, first)
	p := chain(t, "one", "two")
	if err := e.Start(p); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the launch", func() bool { return savedSession(j, p.ID, "t1") != "" })
	first.kill()
	w.mu.Lock()
	delete(w.states, "sess-one")
	w.mu.Unlock()

	next, _ := startDaemon(t, path, &daemon{w: w})
	got := next.Get(p.ID)
	if got == nil || got.State != StatePaused || !strings.Contains(got.Error, "sess-one") {
		t.Fatalf("not paused for the missing session: %+v", got)
	}
	time.Sleep(2500 * time.Millisecond)
	if l := w.launched(); len(l) != 1 {
		t.Fatalf("launches: %v", l)
	}
}

// A planned restart refuses or cuts off a launch while the daemon still runs.
func TestAStoppingDaemonDoesNotFailThePipeline(t *testing.T) {
	for _, c := range []struct {
		name    string
		err     error
		want    State
		launchN int
	}{
		{"refused, so nothing started", fmt.Errorf("start: %w", session.ErrDaemonDraining), StateRunning, 2},
		{"cut off during the launch", fmt.Errorf("%w: %w", errLaunchCutOff, errors.New("killed")), StatePaused, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "pipelines.rec")
			w := &world{states: map[string]string{}}
			first := &daemon{w: w, err: c.err}
			e, j := startDaemon(t, path, first)
			p := chain(t, "one")
			if err := e.Start(p); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "the launch attempt", func() bool { return len(w.launched()) == 1 })
			time.Sleep(2500 * time.Millisecond)
			if rs := j.Records(); rs[0].EndedAt != nil {
				t.Fatalf("ended by the stopping daemon: %+v", rs)
			}
			if l := w.launched(); len(l) != 1 {
				t.Fatalf("the stopping daemon tried again: %v", l)
			}
			next, _ := startDaemon(t, path, &daemon{w: w})
			waitFor(t, "the restarted daemon", func() bool { return len(w.launched()) == c.launchN })
			time.Sleep(2500 * time.Millisecond)
			if got := next.Get(p.ID); got == nil || got.State != c.want {
				t.Fatalf("after the restart: %+v", got)
			}
			if l := w.launched(); len(l) != c.launchN {
				t.Fatalf("launches: %v", l)
			}
		})
	}
}

func TestAResumedPipelineKeepsItsQualityGateBaseline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipelines.rec")
	w := &world{states: map[string]string{}}
	first := &daemon{w: w}
	e, j := startDaemon(t, path, first)
	p := chain(t, "one")
	if err := e.Start(p); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the launch", func() bool { return savedSession(j, p.ID, "t1") != "" })
	first.kill()
	p.baseline = &TestResult{Command: "kept", PassCount: 7}
	if err := e.saveWork(p, ""); err != nil {
		t.Fatal(err)
	}

	next, _ := startDaemon(t, path, &daemon{w: w})
	got := next.Get(p.ID)
	if got == nil || got.baseline == nil || got.baseline.PassCount != 7 {
		t.Fatalf("the baseline was lost: %+v", got)
	}
}

func TestAResumeFileIsSealedWithTheKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipelines.rec")
	key := []byte("0123456789abcdef0123456789abcdef")
	j, err := NewJournal(path, key, false)
	if err != nil {
		t.Fatal(err)
	}
	e := NewExecutor(&daemon{w: &world{states: map[string]string{}}, hang: true}, "shell")
	e.SetJournal(j)
	if err := e.Start(chain(t, "secret words")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path + ".work")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "DWDAT2\n") || strings.Contains(string(data), "secret words") {
		t.Fatalf("not sealed: %.80s", data)
	}
	if _, err := NewJournal(path, key, false); err != nil {
		t.Fatal(err)
	}
}

// Owner restart rule, docs/howto/sessions-deep-dive.md "Gone session records": a task session whose
// terminal is lost while the daemon runs pauses the pipeline; nothing is run again or recorded done.
func TestALostTerminalPausesTheRunningPipeline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipelines.rec")
	w := &world{states: map[string]string{}}
	e, j := startDaemon(t, path, &daemon{w: w})
	p := chain(t, "one", "two")
	if err := e.Start(p); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the launch", func() bool { return savedSession(j, p.ID, "t1") != "" })
	w.set("sess-one", stateTerminalLost)
	waitFor(t, "the pause", func() bool { rs := j.Records(); return len(rs) == 1 && rs[0].State == StatePaused })
	if got := e.Get(p.ID); got.State != StatePaused || !strings.Contains(got.Error, "sess-one") || !strings.Contains(got.Error, "terminal was lost") {
		t.Fatalf("not paused for the lost terminal: %+v", got)
	}
	time.Sleep(2500 * time.Millisecond)
	if l := w.launched(); len(l) != 1 {
		t.Fatalf("launches: %v", l)
	}
}

func TestTheAdapterTellsALostTerminalFromARestart(t *testing.T) {
	mgr, err := session.NewManager("testhost", t.TempDir(), "/bin/echo", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	for id, want := range map[string]string{"aa01": stateTerminalLost, "aa02": stateLost} {
		s := &session.Session{ID: id, FullID: "testhost-" + id, State: session.StateFailed, UpdatedAt: time.Now()}
		s.TerminalLost, s.LostInRestart = want == stateTerminalLost, want == stateLost
		if err := mgr.SaveSession(s); err != nil {
			t.Fatal(err)
		}
		if got := NewManagerAdapter(mgr, "shell").GetSessionState(s.FullID); got != want {
			t.Errorf("%s: state %q, want %q", id, got, want)
		}
	}
}
