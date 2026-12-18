package server

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/supervisorloop"
)

type heldWakeClock struct {
	mu     sync.Mutex
	timers []func()
}

func (c *heldWakeClock) Now() time.Time { return time.Unix(5000, 0) }

func (c *heldWakeClock) AfterFunc(_ time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.timers = append(c.timers, f)
	return func() bool { return true }
}

func (c *heldWakeClock) fire() {
	c.mu.Lock()
	timers := c.timers
	c.timers = nil
	c.mu.Unlock()
	for _, f := range timers {
		f()
	}
}

type restartedWake struct {
	clock *heldWakeClock
	src   *fakeEventSource
	ctl   *SupervisorWakeController
	mu    sync.Mutex
	runs  int
	lines []string
	alert []string
}

type alertingSource struct {
	*fakeEventSource
	r *restartedWake
}

func (s alertingSource) AlertSink() alerts.Sink {
	return func(n alerts.Notice) string {
		title, body := n.Text()
		s.r.mu.Lock()
		defer s.r.mu.Unlock()
		s.r.alert = append(s.r.alert, string(n.Level())+"|"+title+"|"+body)
		return "a1"
	}
}

func bootWake(t *testing.T, path string) *restartedWake {
	t.Helper()
	r := &restartedWake{clock: &heldWakeClock{}, src: &fakeEventSource{}}
	w := wakeOn(wakeEvent.Kind)
	w.CoalesceSeconds = 30
	r.ctl = NewSupervisorWakeController(SupervisorWakeControllerConfig{
		Subscriber: alertingSource{r.src, r},
		Settings: func() supervisorloop.Settings {
			s := supervisorloop.DefaultSettings()
			s.Wake = w
			return s
		},
		Run:     func(supervisorloop.WakeBatch) { r.mu.Lock(); r.runs++; r.mu.Unlock() },
		Session: func() string { return "sup" },
		SendInput: func(_, line string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.lines = append(r.lines, line)
			return nil
		},
		Clock: r.clock, MemoryPath: path,
	})
	t.Cleanup(r.ctl.Close)
	return r
}

func (r *restartedWake) window() { r.clock.fire(); r.ctl.Wait() }

func (r *restartedWake) got() (runs int, lines, alerts []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.runs, append([]string(nil), r.lines...), append([]string(nil), r.alert...)
}

func TestAWakeStillInItsQuietWindowAtARestartIsTypedOnceAfterIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "supervisor_wake_memory.json")
	first := bootWake(t, path)
	first.src.emit(wakeEvent)
	if _, lines, _ := first.got(); len(lines) != 0 {
		t.Fatalf("typed inside the quiet window: %q", lines)
	}

	second := bootWake(t, path)
	second.window()
	runs, lines, _ := second.got()
	if runs != 1 || len(lines) != 1 || !strings.Contains(lines[0], "automaton=p1") {
		t.Fatalf("after the restart: %d pass(es), lines %q; want one pass and the wake typed once", runs, lines)
	}

	third := bootWake(t, path)
	third.window()
	if _, lines, _ := third.got(); len(lines) != 0 {
		t.Fatalf("typed again after a second restart: %q", lines)
	}
}

func TestADamagedWakeMemoryIsKeptAsideSaidAndSavingGoesOn(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	dir := t.TempDir()
	path := filepath.Join(dir, "supervisor_wake_memory.json")
	damaged := []byte("{ not the wake memory")
	if err := os.WriteFile(path, damaged, 0o600); err != nil {
		t.Fatal(err)
	}

	first := bootWake(t, path)
	aside, err := filepath.Glob(path + ".damaged-*")
	if err != nil || len(aside) != 1 {
		t.Fatalf("damaged files kept aside: %v %v", aside, err)
	}
	if data, err := os.ReadFile(aside[0]); err != nil || !bytes.Equal(data, damaged) {
		t.Fatalf("the damaged file was changed: %q %v", data, err)
	}
	_, _, alerts := first.got()
	if len(alerts) != 1 || !strings.HasPrefix(alerts[0], "error|") || !strings.Contains(alerts[0], aside[0]) {
		t.Fatalf("alerts %q, want one error naming the file kept aside", alerts)
	}
	if !strings.Contains(logged.String(), aside[0]) {
		t.Fatalf("the log does not name the file kept aside:\n%s", logged.String())
	}

	first.src.emit(wakeEvent)
	second := bootWake(t, path)
	second.window()
	if _, lines, alerts := second.got(); len(lines) != 1 || len(alerts) != 0 {
		t.Fatalf("after the restart: lines %q alerts %q; want the saved wake typed once and no new alert", lines, alerts)
	}
}

func TestADamagedWakeMemoryThatCannotBeMovedIsLeftAloneAndSaid(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "supervisor_wake_memory.json")
	if err := os.WriteFile(path, []byte("{ damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	r := bootWake(t, path)
	r.src.emit(wakeEvent)
	r.window()
	_, lines, alerts := r.got()
	if len(alerts) != 1 || !strings.Contains(alerts[0], "not saved") {
		t.Fatalf("alerts %q, want one saying wakes are not saved", alerts)
	}
	if len(lines) != 1 {
		t.Fatalf("lines %q, want the wake still typed", lines)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "{ damaged" {
		t.Fatalf("the damaged file was changed: %q %v", data, err)
	}
}
