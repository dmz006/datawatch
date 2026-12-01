package council

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type callLog struct {
	mu      sync.Mutex
	prompts []string
}

func (c *callLog) add(p string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.prompts = append(c.prompts, p)
	return len(c.prompts)
}

func (c *callLog) all() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.prompts...)
}

func restartOrch(dir string, fn InferenceFn) *Orchestrator {
	o := NewOrchestrator(dir)
	o.LLMRef = "test-llm"
	o.MaxParallel = 1
	o.InferenceFn = fn
	return o
}

// cutOffAfter starts a run whose call number answered+1 never returns, which is what
// a daemon killed at that moment leaves on disk.
func cutOffAfter(t *testing.T, dir string, answered int, mode Mode) (*Orchestrator, string) {
	t.Helper()
	log := &callLog{}
	reached := make(chan struct{})
	o := restartOrch(dir, func(_ context.Context, _, _, _, prompt, _ string) (string, string, error) {
		n := log.add(prompt)
		if n > answered {
			close(reached)
			select {}
		}
		return fmt.Sprintf("before-%d", n), "", nil
	})
	id, err := o.StartAsync("cache it?", []string{"contrarian", "perf-hawk"}, mode)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("run never reached the cut-off call")
	}
	return o, id
}

func answering(log *callLog) InferenceFn {
	return func(_ context.Context, _, _, _, prompt, _ string) (string, string, error) {
		return fmt.Sprintf("after-%d", log.add(prompt)), "", nil
	}
}

func waitEnded(t *testing.T, o *Orchestrator, id string) *Run {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if run, err := o.LoadRun(id); err == nil && !run.Running {
			return run
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("run did not end")
	return nil
}

func TestACouncilRunCutOffByARestartKeepsFinishedRounds(t *testing.T) {
	dir := t.TempDir()
	_, id := cutOffAfter(t, dir, 3, ModeDebate)

	log := &callLog{}
	o := restartOrch(dir, answering(log))
	saved, err := o.LoadRun(id)
	if err != nil {
		t.Fatalf("the cut-off run was not saved: %v", err)
	}
	if !saved.Running || len(saved.Rounds) != 1 {
		t.Fatalf("saved running=%v rounds=%d, want running with 1 round", saved.Running, len(saved.Rounds))
	}
	o.ResumeInterrupted()
	run := waitEnded(t, o, id)

	if got := len(log.all()); got != 5 {
		t.Errorf("model calls after restart = %d, want 5 (rounds 2 and 3 plus synthesis)", got)
	}
	if len(run.Rounds) != 3 || !reflect.DeepEqual(run.Rounds[0], saved.Rounds[0]) {
		t.Fatalf("rounds = %+v, want 3 with round 1 unchanged", run.Rounds)
	}
	if run.Rounds[1].Index != 2 || run.Rounds[2].Index != 3 {
		t.Errorf("round numbers = %d, %d", run.Rounds[1].Index, run.Rounds[2].Index)
	}
	if first := log.all(); len(first) > 0 && !strings.Contains(first[0], "before-1") {
		t.Errorf("round 2 prompt lost the finished round: %q", first[0])
	}
	if !strings.Contains(run.Note, "restart") || !strings.Contains(run.Note, "continued at round 2 of 3") {
		t.Errorf("note = %q", run.Note)
	}
	if run.Consensus == "" || run.FinishedAt.IsZero() {
		t.Errorf("run not finished: %+v", run)
	}
}

func TestACouncilRunCutOffInRoundOneIsContinued(t *testing.T) {
	dir := t.TempDir()
	_, id := cutOffAfter(t, dir, 0, ModeQuick)

	log := &callLog{}
	o := restartOrch(dir, answering(log))
	o.ResumeInterrupted()
	run := waitEnded(t, o, id)
	if len(log.all()) != 3 || len(run.Rounds) != 1 || !strings.Contains(run.Note, "continued at round 1 of 1") {
		t.Fatalf("calls=%d rounds=%d note=%q", len(log.all()), len(run.Rounds), run.Note)
	}
}

func TestACouncilRunCutOffInSynthesisOnlySynthesizesAgain(t *testing.T) {
	dir := t.TempDir()
	_, id := cutOffAfter(t, dir, 2, ModeQuick)

	log := &callLog{}
	o := restartOrch(dir, answering(log))
	o.ResumeInterrupted()
	run := waitEnded(t, o, id)
	if len(log.all()) != 1 || len(run.Rounds) != 1 || !strings.Contains(run.Note, "synthesis") {
		t.Fatalf("calls=%d rounds=%d note=%q", len(log.all()), len(run.Rounds), run.Note)
	}
}

func TestACutOffCouncilRunWithAPersonaGoneRunsAgainAndSaysSo(t *testing.T) {
	dir := t.TempDir()
	_, id := cutOffAfter(t, dir, 3, ModeDebate)

	log := &callLog{}
	o := restartOrch(dir, answering(log))
	if err := o.RemovePersona("perf-hawk"); err != nil {
		t.Fatal(err)
	}
	o.ResumeInterrupted()
	run := waitEnded(t, o, id)

	if got := len(log.all()); got != 4 {
		t.Errorf("model calls = %d, want 4 (3 rounds of one persona plus synthesis)", got)
	}
	if !reflect.DeepEqual(run.Personas, []string{"contrarian"}) || len(run.Rounds) != 3 {
		t.Fatalf("personas=%v rounds=%d", run.Personas, len(run.Rounds))
	}
	if strings.Contains(run.Rounds[0].Responses["contrarian"], "before-") {
		t.Errorf("round 1 was not run again: %+v", run.Rounds[0])
	}
	if !strings.Contains(run.Note, "perf-hawk") || !strings.Contains(run.Note, "ran again from round 1") {
		t.Errorf("note = %q", run.Note)
	}
}

func TestACutOffCouncilRunThatCannotRunAtAllKeepsItsRoundsAndSaysSo(t *testing.T) {
	for name, breakIt := range map[string]func(t *testing.T, o *Orchestrator){
		"no LLM setting": func(_ *testing.T, o *Orchestrator) { o.LLMRef = "" },
		"no personas left": func(t *testing.T, o *Orchestrator) {
			for _, p := range []string{"contrarian", "perf-hawk"} {
				if err := o.RemovePersona(p); err != nil {
					t.Fatal(err)
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			_, id := cutOffAfter(t, dir, 3, ModeDebate)
			log := &callLog{}
			o := restartOrch(dir, answering(log))
			breakIt(t, o)
			o.ResumeInterrupted()
			o.ResumeInterrupted()
			run, err := o.LoadRun(id)
			if err != nil {
				t.Fatal(err)
			}
			if len(log.all()) != 0 || len(run.Rounds) != 1 {
				t.Fatalf("calls=%d rounds=%d", len(log.all()), len(run.Rounds))
			}
			if strings.Count(run.Note, "cannot continue or run again") != 1 {
				t.Errorf("note = %q", run.Note)
			}
		})
	}
}

func TestACancelledCouncilRunStaysCancelledAfterARestart(t *testing.T) {
	dir := t.TempDir()
	// The cut-off call ignores cancellation, so the restart lands before the run can wind down.
	old, id := cutOffAfter(t, dir, 3, ModeDebate)
	if !old.Cancel(id) {
		t.Fatal("cancel refused")
	}

	log := &callLog{}
	o := restartOrch(dir, answering(log))
	o.ResumeInterrupted()
	run, err := o.LoadRun(id)
	if err != nil {
		t.Fatal(err)
	}
	if !run.Cancelled || run.Running || run.FinishedAt.IsZero() || len(log.all()) != 0 {
		t.Fatalf("cancelled=%v running=%v calls=%d", run.Cancelled, run.Running, len(log.all()))
	}
}

func TestACouncilRunCancelledInItsLastRoundIsSavedAsCancelled(t *testing.T) {
	reached := make(chan struct{}, 2)
	o := restartOrch(t.TempDir(), func(ctx context.Context, _, _, _, _, _ string) (string, string, error) {
		reached <- struct{}{}
		<-ctx.Done()
		return "", "", ctx.Err()
	})
	ended := make(chan string, 1)
	o.EventFn = func(_, event string, _ map[string]any) {
		if event == "run_completed" || event == "run_cancelled" {
			ended <- event
		}
	}
	id, err := o.StartAsync("cache it?", []string{"contrarian"}, ModeQuick)
	if err != nil {
		t.Fatal(err)
	}
	<-reached
	o.Cancel(id)
	event := <-ended
	// The final save follows the event; Cancel forgets the run only after it.
	for deadline := time.Now().Add(10 * time.Second); o.Cancel(id) && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	run, err := o.LoadRun(id)
	if err != nil {
		t.Fatal(err)
	}
	if event != "run_cancelled" || !run.Cancelled || run.Running {
		t.Fatalf("event=%s cancelled=%v running=%v", event, run.Cancelled, run.Running)
	}
}

func TestACutOffCouncilRunThatCannotRunAtAllCanBeCancelled(t *testing.T) {
	for name, breakIt := range map[string]func(t *testing.T, o *Orchestrator){
		"no LLM setting": func(_ *testing.T, o *Orchestrator) { o.LLMRef = "" },
		"no personas left": func(t *testing.T, o *Orchestrator) {
			for _, p := range []string{"contrarian", "perf-hawk"} {
				if err := o.RemovePersona(p); err != nil {
					t.Fatal(err)
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			_, id := cutOffAfter(t, dir, 3, ModeDebate)
			log := &callLog{}
			o := restartOrch(dir, answering(log))
			breakIt(t, o)
			o.ResumeInterrupted()
			if !o.Cancel(id) {
				t.Fatal("cancel refused for a run shown as running")
			}
			o2 := restartOrch(dir, answering(log))
			o2.ResumeInterrupted()
			run, err := o2.LoadRun(id)
			if err != nil {
				t.Fatal(err)
			}
			if !run.Cancelled || run.Running || run.FinishedAt.IsZero() || len(log.all()) != 0 {
				t.Fatalf("cancelled=%v running=%v calls=%d", run.Cancelled, run.Running, len(log.all()))
			}
		})
	}
}
