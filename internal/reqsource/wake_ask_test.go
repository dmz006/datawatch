package reqsource

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/delivery"
)

// wakeFakeObserver makes a request only when a condition turns from false to true, as the store does.
type wakeFakeObserver struct {
	calls, made int
	err         error
	holding     map[string]bool
}

func (f *wakeFakeObserver) Observe(_ context.Context, cond delivery.Condition) (delivery.RequestView, bool, error) {
	f.calls++
	if f.err != nil {
		return delivery.RequestView{}, false, f.err
	}
	if f.holding == nil {
		f.holding = map[string]bool{}
	}
	was := f.holding[cond.ID]
	f.holding[cond.ID] = cond.Holds
	if !cond.Holds || was {
		return delivery.RequestView{}, false, nil
	}
	f.made++
	return delivery.RequestView{Request: delivery.Request{ID: "request-" + strconv.Itoa(f.made)}}, true, nil
}

func TestSrcWakeConditionHoldsIDsOnly(t *testing.T) {
	const secret = "SECRET words in the event"
	base := WakeAskInput{ProjectID: "proj_a", Kind: "task.failed", AutomatonID: "auto-1", Holds: true,
		Lines: []string{"task x failed", secret}}
	cond, err := BuildWakeCondition(base)
	if err != nil {
		t.Fatal(err)
	}
	if !cond.Holds {
		t.Fatal("Holds was not carried over")
	}
	in := cond.Request(7)
	if in.Kind != delivery.ReqWake || in.Role != delivery.RoleSupervisor ||
		in.Scope != (delivery.Scope{Kind: delivery.ScopeProject, ID: "proj_a"}) ||
		in.Source != (delivery.SourceRef{Type: "wake", ID: "auto-1"}) {
		t.Fatalf("request = %+v", in)
	}
	if want := "supervisor wake: task x failed; " + secret; in.Content.Ask != want {
		t.Fatalf("Ask = %q, want %q", in.Content.Ask, want)
	}
	for _, readable := range []string{cond.ID, in.Key, in.Scope.ID, in.Source.Type, in.Source.ID} {
		if strings.Contains(readable, "SECRET") {
			t.Fatalf("free words in a readable field: %q", readable)
		}
	}

	project := base
	project.AutomatonID, project.Lines = "", nil
	other, err := BuildWakeCondition(project)
	if err != nil {
		t.Fatal(err)
	}
	if got := other.Request(1); got.Source.ID != "proj_a" || got.Content.Ask != "supervisor wake: task.failed" {
		t.Fatalf("project level request = %+v", got)
	}
	if other.ID == cond.ID {
		t.Fatalf("two different conditions share the ID %q", cond.ID)
	}

	f := &wakeFakeObserver{}
	var made []string
	for _, holds := range []bool{true, true, false, true} {
		step := base
		step.Holds = holds
		id, created, err := ObserveWake(context.Background(), f, step)
		if err != nil {
			t.Fatal(err)
		}
		if created {
			made = append(made, id)
		} else if id != "" {
			t.Fatalf("nothing created but ID %q returned", id)
		}
	}
	if f.calls != 4 || len(made) != 2 || made[0] == made[1] {
		t.Fatalf("calls=%d requests=%v, want every observation passed on and two different requests", f.calls, made)
	}

	forwarded := base
	forwarded.Forwarded = true
	refused := &wakeFakeObserver{}
	if id, created, err := ObserveWake(context.Background(), refused, forwarded); !errors.Is(err, delivery.ErrCrossHost) || id != "" || created || refused.calls != 0 {
		t.Fatalf("forwarded event: id=%q created=%v calls=%d err=%v", id, created, refused.calls, err)
	}

	bad := map[string]func(*WakeAskInput){
		"no project":             func(w *WakeAskInput) { w.ProjectID = "" },
		"no kind":                func(w *WakeAskInput) { w.Kind = "" },
		"task without automaton": func(w *WakeAskInput) { w.AutomatonID, w.TaskID = "", "task-1" },
		"bad project":            func(w *WakeAskInput) { w.ProjectID = "two words" },
		"bad kind":               func(w *WakeAskInput) { w.Kind = "two words" },
		"bad task":               func(w *WakeAskInput) { w.TaskID = "two words" },
	}
	for name, spoil := range bad {
		input := base
		spoil(&input)
		obs := &wakeFakeObserver{}
		if _, _, err := ObserveWake(context.Background(), obs, input); !errors.Is(err, delivery.ErrRequestInput) || obs.calls != 0 {
			t.Fatalf("%s: calls=%d err=%v, want a refusal before the store", name, obs.calls, err)
		}
	}

	down := errors.New("store down")
	if _, created, err := ObserveWake(context.Background(), &wakeFakeObserver{err: down}, base); !errors.Is(err, down) || created {
		t.Fatalf("store error: created=%v err=%v", created, err)
	}
}
