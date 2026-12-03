package delivery

import (
	"context"
	"errors"
	"testing"
)

type rulesCreateFake struct {
	createdOut    bool
	createdOutFor func(idx int) bool
	errAt         int
	err           error
	called        []Caller
}

func (f *rulesCreateFake) Create(_ context.Context, c Caller, _ CreateInput) (RequestView, bool, error) {
	calledAt := len(f.called)
	f.called = append(f.called, c)
	if f.errAt > 0 && calledAt == f.errAt-1 {
		return RequestView{}, false, f.err
	}
	if f.createdOutFor != nil {
		return RequestView{}, f.createdOutFor(calledAt), nil
	}
	return RequestView{}, f.createdOut, nil
}

type rulesCreateAlarmFake struct {
	openOut    bool
	openErr    error
	openCalls  int
	raised     []int
	raiseCalls int
	raiseErr   error
}

func (a *rulesCreateAlarmFake) Open() (bool, error) {
	a.openCalls++
	return a.openOut, a.openErr
}

func (a *rulesCreateAlarmFake) Raise(waiting int) error {
	a.raiseCalls++
	a.raised = append(a.raised, waiting)
	// once raised, the alarm stays open
	a.openOut = true
	return a.raiseErr
}

func rulesPending(n int) []CreateInput {
	p := make([]CreateInput, n)
	for i := range p {
		p[i] = CreateInput{Kind: ReqRules}
	}
	return p
}

func checkCaller(t *testing.T, f *rulesCreateFake) {
	t.Helper()
	for _, c := range f.called {
		if c.Kind != CallerDatawatch {
			t.Errorf("caller kind = %v, want %v", c.Kind, CallerDatawatch)
		}
		if c.Surface != SurfaceDaemon {
			t.Errorf("caller surface = %v, want %v", c.Surface, SurfaceDaemon)
		}
	}
}

func TestRulesCreateStopsAtFiftyWithOneAlarm(t *testing.T) {
	ctx := context.Background()

	t.Run("500 pending stops at 50 with one alarm", func(t *testing.T) {
		creator := &rulesCreateFake{createdOut: true}
		alarm := &rulesCreateAlarmFake{}
		result, err := CreateRulesRequests(ctx, creator, alarm, rulesPending(500))
		if err != nil {
			t.Fatalf("error = %v, want nil", err)
		}
		if result.Created != 50 || result.Waiting != 450 {
			t.Fatalf("result = %+v, want {Created: 50 Waiting: 450}", result)
		}
		if alarm.raiseCalls != 1 || len(alarm.raised) != 1 || alarm.raised[0] != 450 {
			t.Fatalf("raiseCalls = %d, raised = %v, want one Raise(450)", alarm.raiseCalls, alarm.raised)
		}
		if len(creator.called) != 50 {
			t.Fatalf("create calls = %d, want 50", len(creator.called))
		}
		checkCaller(t, creator)

		secondCreator := &rulesCreateFake{createdOut: true}
		second, err := CreateRulesRequests(ctx, secondCreator, alarm, rulesPending(500))
		if err != nil {
			t.Fatalf("second error = %v, want nil", err)
		}
		if second.Created != 0 || second.Waiting != 500 {
			t.Fatalf("second result = %+v, want {Created: 0 Waiting: 500}", second)
		}
		if len(secondCreator.called) != 0 {
			t.Fatalf("second create calls = %d, want 0", len(secondCreator.called))
		}
		if alarm.raiseCalls != 1 {
			t.Fatalf("raiseCalls = %d, want still 1", alarm.raiseCalls)
		}
	})

	t.Run("exactly 50 pending creates all without alarm", func(t *testing.T) {
		creator := &rulesCreateFake{createdOut: true}
		alarm := &rulesCreateAlarmFake{}
		result, err := CreateRulesRequests(ctx, creator, alarm, rulesPending(50))
		if err != nil {
			t.Fatalf("error = %v, want nil", err)
		}
		if result.Created != 50 || result.Waiting != 0 {
			t.Fatalf("result = %+v, want {Created: 50 Waiting: 0}", result)
		}
		if len(creator.called) != 50 {
			t.Fatalf("create calls = %d, want 50", len(creator.called))
		}
		if alarm.raiseCalls != 0 {
			t.Fatalf("raiseCalls = %d, want 0", alarm.raiseCalls)
		}
		checkCaller(t, creator)
	})

	t.Run("created-false answers do not count", func(t *testing.T) {
		creator := &rulesCreateFake{createdOutFor: func(idx int) bool { return idx < 40 }}
		alarm := &rulesCreateAlarmFake{}
		result, err := CreateRulesRequests(ctx, creator, alarm, rulesPending(60))
		if err != nil {
			t.Fatalf("error = %v, want nil", err)
		}
		if result.Created != 40 || result.Waiting != 0 {
			t.Fatalf("result = %+v, want {Created: 40 Waiting: 0}", result)
		}
		if len(creator.called) != 60 {
			t.Fatalf("create calls = %d, want 60", len(creator.called))
		}
		if alarm.raiseCalls != 0 {
			t.Fatalf("raiseCalls = %d, want 0", alarm.raiseCalls)
		}
		checkCaller(t, creator)
	})

	t.Run("create error stops the pass and returns the error", func(t *testing.T) {
		creator := &rulesCreateFake{createdOut: true, errAt: 3, err: ErrCannotRecord}
		alarm := &rulesCreateAlarmFake{}
		result, err := CreateRulesRequests(ctx, creator, alarm, rulesPending(5))
		if !errors.Is(err, ErrCannotRecord) {
			t.Fatalf("error = %v, want ErrCannotRecord", err)
		}
		if result.Created != 2 || result.Waiting != 3 {
			t.Fatalf("result = %+v, want {Created: 2 Waiting: 3}", result)
		}
		if len(creator.called) != 3 {
			t.Fatalf("create calls = %d, want 3 (fourth item never tried)", len(creator.called))
		}
		if alarm.raiseCalls != 0 {
			t.Fatalf("raiseCalls = %d, want 0", alarm.raiseCalls)
		}
		checkCaller(t, creator)
	})

	t.Run("open error creates nothing", func(t *testing.T) {
		openErr := errors.New("alarm open failed")
		creator := &rulesCreateFake{createdOut: true}
		alarm := &rulesCreateAlarmFake{openErr: openErr}
		result, err := CreateRulesRequests(ctx, creator, alarm, rulesPending(10))
		if !errors.Is(err, openErr) {
			t.Fatalf("error = %v, want open error", err)
		}
		if result.Created != 0 || result.Waiting != 10 {
			t.Fatalf("result = %+v, want {Created: 0 Waiting: 10}", result)
		}
		if len(creator.called) != 0 {
			t.Fatalf("create calls = %d, want 0", len(creator.called))
		}
		if alarm.raiseCalls != 0 {
			t.Fatalf("raiseCalls = %d, want 0", alarm.raiseCalls)
		}
	})

	t.Run("one non-rules kind creates nothing", func(t *testing.T) {
		pending := rulesPending(3)
		pending[1] = CreateInput{Kind: ReqAsk}
		creator := &rulesCreateFake{createdOut: true}
		alarm := &rulesCreateAlarmFake{}
		result, err := CreateRulesRequests(ctx, creator, alarm, pending)
		if !errors.Is(err, ErrRequestInput) {
			t.Fatalf("error = %v, want ErrRequestInput", err)
		}
		if result.Created != 0 {
			t.Fatalf("result.Created = %d, want 0", result.Created)
		}
		if len(creator.called) != 0 {
			t.Fatalf("create calls = %d, want 0", len(creator.called))
		}
		if alarm.openCalls != 0 {
			t.Fatalf("open calls = %d, want 0", alarm.openCalls)
		}
		if alarm.raiseCalls != 0 {
			t.Fatalf("raiseCalls = %d, want 0", alarm.raiseCalls)
		}
	})

	t.Run("raise error is returned with the pass results", func(t *testing.T) {
		raiseErr := errors.New("alarm raise failed")
		creator := &rulesCreateFake{createdOut: true}
		alarm := &rulesCreateAlarmFake{raiseErr: raiseErr}
		result, err := CreateRulesRequests(ctx, creator, alarm, rulesPending(60))
		if !errors.Is(err, raiseErr) {
			t.Fatalf("error = %v, want raise error", err)
		}
		if result.Created != 50 || result.Waiting != 10 {
			t.Fatalf("result = %+v, want {Created: 50 Waiting: 10}", result)
		}
		if alarm.raiseCalls != 1 {
			t.Fatalf("raiseCalls = %d, want 1", alarm.raiseCalls)
		}
		checkCaller(t, creator)
	})

	t.Run("no pending does not touch the alarm", func(t *testing.T) {
		creator := &rulesCreateFake{}
		alarm := &rulesCreateAlarmFake{}
		result, err := CreateRulesRequests(ctx, creator, alarm, nil)
		if err != nil {
			t.Fatalf("error = %v, want nil", err)
		}
		if result.Created != 0 || result.Waiting != 0 {
			t.Fatalf("result = %+v, want zero result", result)
		}
		if alarm.openCalls != 0 {
			t.Fatalf("open calls = %d, want 0", alarm.openCalls)
		}
		if len(creator.called) != 0 {
			t.Fatalf("create calls = %d, want 0", len(creator.called))
		}
	})
}
