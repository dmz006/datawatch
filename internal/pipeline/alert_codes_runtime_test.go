package pipeline

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dmz006/datawatch/internal/alerts"
)

type refusedForGood struct{}

func (refusedForGood) Error() string { return "the model is not available" }
func (refusedForGood) NoRetry() bool { return true }

type panickingStarter struct{}

func (panickingStarter) StartSession(string, string, string) (string, error) { panic("boom") }
func (panickingStarter) GetSessionState(string) string                       { return "running" }

type unsavedLaunchStarter struct{ j *Journal }

func (unsavedLaunchStarter) StartSession(string, string, string) (string, error) { return "", nil }
func (unsavedLaunchStarter) GetSessionState(string) string                       { return "running" }
func (s unsavedLaunchStarter) StartSessionAdmitted(_, _, _ string, mark func() error) (string, error) {
	s.j.beforeWrite = func() error { return errors.New("disk full") }
	return "", mark()
}

func pipelineAlertStore(t *testing.T) *alerts.Store {
	t.Helper()
	store, err := alerts.NewStore(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	alerts.SetGlobal(store)
	t.Cleanup(func() { alerts.SetGlobal(nil) })
	return store
}

func oneAlert(t *testing.T, store *alerts.Store) *alerts.Alert {
	t.Helper()
	waitFor(t, "the alert", func() bool { return len(store.List()) >= 1 })
	got := store.List()
	if len(got) != 1 {
		t.Fatalf("alerts = %d, want 1", len(got))
	}
	return got[0]
}

func requirePipelineAlert(t *testing.T, a *alerts.Alert, code string, level alerts.Level, args []string, title, body string) {
	t.Helper()
	if a.Code != code || a.Level != level || !reflect.DeepEqual(a.Args, args) {
		t.Fatalf("alert = code %q level %q args %q, want code %q level %q args %q", a.Code, a.Level, a.Args, code, level, args)
	}
	gt, gb, ok := alerts.Render(a.Code, a.Args)
	if !ok || gt != title || gb != body {
		t.Fatalf("English = %q / %q (ok %v), want %q / %q", gt, gb, ok, title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimePipelineTaskAlertsCarryTheirCodeAndValues(t *testing.T) {
	t.Run("a task session fails", func(t *testing.T) {
		store := pipelineAlertStore(t)
		w := &world{states: map[string]string{}}
		e, j := startDaemon(t, filepath.Join(t.TempDir(), "pipelines.rec"), &daemon{w: w})
		p := chain(t, "one", "two")
		if err := e.Start(p); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the launch", func() bool { return savedSession(j, p.ID, "t1") != "" })
		w.set("sess-one", "failed")
		a := oneAlert(t, store)
		requirePipelineAlert(t, a, "pipeline_task_failed", alerts.LevelWarn, []string{"t1", "a chain", "sess-one", "failed"},
			"Pipeline task failed", "task t1 in pipeline a chain failed (session sess-one: failed)")
	})
	t.Run("a task session loses its terminal", func(t *testing.T) {
		store := pipelineAlertStore(t)
		w := &world{states: map[string]string{}}
		e, j := startDaemon(t, filepath.Join(t.TempDir(), "pipelines.rec"), &daemon{w: w})
		p := chain(t, "one", "two")
		if err := e.Start(p); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the launch", func() bool { return savedSession(j, p.ID, "t1") != "" })
		w.set("sess-one", stateTerminalLost)
		a := oneAlert(t, store)
		requirePipelineAlert(t, a, "pipeline_paused_terminal_lost", alerts.LevelWarn, []string{p.ID, "a chain", e.Get(p.ID).Error},
			"Pipeline paused", "pipeline "+p.ID+" (a chain) was paused: "+e.Get(p.ID).Error+". Nothing more is started.")
	})
	t.Run("a task is refused for good", func(t *testing.T) {
		store := pipelineAlertStore(t)
		w := &world{states: map[string]string{}}
		e, _ := startDaemon(t, filepath.Join(t.TempDir(), "pipelines.rec"), &daemon{w: w, err: refusedForGood{}})
		p := chain(t, "one", "two")
		if err := e.Start(p); err != nil {
			t.Fatal(err)
		}
		a := oneAlert(t, store)
		requirePipelineAlert(t, a, "pipeline_task_not_started", alerts.LevelWarn, []string{"t1", p.ID, "a chain", "the model is not available"},
			"Pipeline task not started", "task t1 in pipeline "+p.ID+" (a chain) was not started: the model is not available")
	})
	t.Run("a launch cannot be saved", func(t *testing.T) {
		store := pipelineAlertStore(t)
		j, err := NewJournal(filepath.Join(t.TempDir(), "pipelines.rec"), nil, false)
		if err != nil {
			t.Fatal(err)
		}
		e := NewExecutor(unsavedLaunchStarter{j: j}, "shell")
		e.SetJournal(j)
		p := chain(t, "one", "two")
		if err := e.Start(p); err != nil {
			t.Fatal(err)
		}
		a := oneAlert(t, store)
		requirePipelineAlert(t, a, "pipeline_task_not_started_not_saved", alerts.LevelWarn, []string{"t1", p.ID, "a chain", "disk full"},
			"Pipeline task not started", "task t1 in pipeline "+p.ID+" (a chain) was not started: its launch could not be saved: disk full")
	})
	t.Run("the executor panics", func(t *testing.T) {
		store := pipelineAlertStore(t)
		e := NewExecutor(panickingStarter{}, "shell")
		p := chain(t, "one", "two")
		if err := e.Start(p); err != nil {
			t.Fatal(err)
		}
		a := oneAlert(t, store)
		requirePipelineAlert(t, a, "pipeline_executor_panic", alerts.LevelError, []string{p.ID, "a chain", "boom"},
			"Pipeline executor panic", "pipeline "+p.ID+" (a chain): boom")
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimePipelinePausedAfterRestartAlertCarriesItsCode(t *testing.T) {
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

	store := pipelineAlertStore(t)
	next, _ := startDaemon(t, path, &daemon{w: w})
	why := next.Get(p.ID).Error
	a := oneAlert(t, store)
	requirePipelineAlert(t, a, "pipeline_paused_after_restart", alerts.LevelWarn, []string{p.ID, "a chain", why},
		"Pipeline paused", "pipeline "+p.ID+" (a chain) was paused after a restart: "+why+". Nothing more is started.")
}
