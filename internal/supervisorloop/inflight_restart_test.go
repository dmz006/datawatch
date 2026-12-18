package supervisorloop

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
)

type restartRig struct {
	t       *testing.T
	path    string
	engine  *Engine
	store   *memStore
	journal *Journal
	alerts  []string

	mu    sync.Mutex
	calls []string
	// die names the step during which the daemon is killed.
	die    string
	died   chan struct{}
	freeze chan struct{}
}

func bootRig(t *testing.T, path, die string) *restartRig {
	t.Helper()
	j, err := OpenJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	e, _, st := newEngine(&fakeClient{})
	e.Journal = j
	g := &restartRig{t: t, path: path, engine: e, store: st, journal: j, die: die,
		died: make(chan struct{}), freeze: make(chan struct{})}
	if err := e.Recover(func(n alertspkg.Notice) {
		title, body := n.Text()
		if args := n.Args(); n.Code() != "supervisor_loop_review_needed" || n.Level() != alertspkg.LevelWarn || len(args) != 2 || args[0] == "" || args[1] == "" {
			t.Errorf("notice = code %q level %q args %q, want supervisor_loop_review_needed warn [step message]", n.Code(), n.Level(), args)
		}
		g.alerts = append(g.alerts, title+": "+body)
	}); err != nil {
		t.Fatal(err)
	}
	return g
}

func (g *restartRig) step(ctx context.Context, name string) {
	_, _ = g.engine.Run(ctx, Job{Name: name, Kind: KindMechanical, Exec: func(context.Context, string) (string, error) {
		g.mu.Lock()
		g.calls = append(g.calls, name)
		g.mu.Unlock()
		if name == g.die {
			close(g.died)
			<-g.freeze // a killed daemon saves nothing more
		}
		return "done", nil
	}}, "")
}

func (g *restartRig) runner(steps []string, ran *[]string) *Runner {
	r := NewRunner(func(b WakeBatch) {
		for _, ev := range b.Events {
			*ran = append(*ran, ev.AutomatonID)
		}
		for _, s := range steps {
			g.step(WithPass(context.Background(), b.Run), s)
		}
	})
	r.SetJournal(g.journal)
	return r
}

func (g *restartRig) said(parts ...string) bool {
	for _, rec := range g.store.recs {
		all := true
		for _, p := range parts {
			all = all && strings.Contains(rec.Job+" "+rec.Detail, p)
		}
		if all {
			return true
		}
	}
	return false
}

// cut runs a wake run with a queued follow-up and kills the daemon during die.
func cut(t *testing.T, path string, steps []string, die string) {
	t.Helper()
	g := bootRig(t, path, die)
	var ran []string
	r := g.runner(steps, &ran)
	r.Submit(runnerBatch("first"))
	<-g.died
	r.Submit(runnerBatch("followup"))
}

func TestACutOffLoopRunDoesNotRepeatAFinishedStepAndPausesAnUnknownAction(t *testing.T) {
	steps := []string{"run_merge_until_conflict", "lane_count", "deploy_after_ship", "cleanup_sweep"}

	t.Run("a cut-off step safe to repeat runs again and says so", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "j.json")
		cut(t, path, steps, "lane_count")
		g := bootRig(t, path, "")
		var ran []string
		r := g.runner(steps, &ran)
		r.Resume()
		r.Wait()
		want := []string{"lane_count", "deploy_after_ship", "cleanup_sweep",
			"run_merge_until_conflict", "lane_count", "deploy_after_ship", "cleanup_sweep"}
		if !slices.Equal(g.calls, want) {
			t.Fatalf("steps after restart = %v, want %v", g.calls, want)
		}
		if !slices.Equal(ran, []string{"first", "followup"}) {
			t.Fatalf("runs after restart = %v", ran)
		}
		if !g.said("lane_count", "cut off by a daemon restart", "runs again") {
			t.Fatalf("restart not reported: %+v", g.store.recs)
		}
	})

	t.Run("a cut-off action pauses the run until run by hand", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "j.json")
		cut(t, path, steps, "deploy_after_ship")
		g := bootRig(t, path, "")
		var ran []string
		r := g.runner(steps, &ran)
		r.Resume()
		r.Submit(runnerBatch("later"))
		r.Wait()
		if len(g.calls) != 0 || len(ran) != 0 {
			t.Fatalf("paused run still ran: steps %v runs %v", g.calls, ran)
		}
		if !g.said("deploy_after_ship", "paused") || len(g.alerts) != 1 || !strings.HasPrefix(g.alerts[0], "Supervisor loop: review needed: deploy_after_ship: ") {
			t.Fatalf("pause not reported: %v %+v", g.alerts, g.store.recs)
		}
		g.step(WithPass(context.Background(), ""), "deploy_after_ship")
		if len(g.calls) != 0 {
			t.Fatalf("a scheduled pass repeated the paused step: %v", g.calls)
		}

		// A second restart keeps the pause and the follow-up.
		g = bootRig(t, path, "")
		ran = nil
		r = g.runner(steps, &ran)
		r.Resume()
		r.Wait()
		if len(g.calls) != 0 {
			t.Fatalf("pause lost on the second restart: %v", g.calls)
		}

		g.step(context.Background(), "deploy_after_ship") // the operator's hand run
		r.Wait()
		want := []string{"deploy_after_ship", "cleanup_sweep",
			"run_merge_until_conflict", "lane_count", "deploy_after_ship", "cleanup_sweep"}
		if !slices.Equal(g.calls, want) {
			t.Fatalf("steps after the hand run = %v, want %v", g.calls, want)
		}
		if !slices.Equal(ran, []string{"first", "followup", "later"}) {
			t.Fatalf("runs after the hand run = %v", ran)
		}
	})

	t.Run("a cut-off wake line is not typed again", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "j.json")
		g := bootRig(t, path, "")
		held := make(chan struct{})
		typing := make(chan string)
		r := NewRunner(func(b WakeBatch) {
			if _, err := g.journal.Track(b.Run, WakeLineStep, g.engine.Clock.Now()); err != nil {
				t.Error(err)
			}
			typing <- b.Run
			<-held
		})
		// The released run still saves its journal; wait before the folder is removed.
		defer func() { close(held); r.Wait() }()
		r.SetJournal(g.journal)
		r.Submit(runnerBatch("first"))
		run := <-typing

		g = bootRig(t, path, "")
		if !g.journal.StepDone(run, WakeLineStep) || g.journal.Blocked(run) {
			t.Fatal("the cut-off line must count as spent and not pause the run")
		}
		if !g.said(WakeLineStep, "will not type it again") || len(g.alerts) != 1 {
			t.Fatalf("not reported: %v %+v", g.alerts, g.store.recs)
		}
	})
}
