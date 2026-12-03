package main

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/supervisorloop"
)

type openReqSrcLister struct {
	views  []delivery.RequestView
	err    error
	calls  int
	caller delivery.Caller
	filter delivery.RequestFilter
}

func (l *openReqSrcLister) List(_ context.Context, c delivery.Caller, f delivery.RequestFilter) ([]delivery.RequestView, error) {
	l.calls++
	l.caller = c
	l.filter = f
	if l.err != nil {
		return nil, l.err
	}
	return l.views, nil
}

// Source: docs/howto/supervisor-fresh-sessions.md, "The three layers" (open requests section; closed ones left out).
func TestSupervisorOpenRequestsListsOnlyOpenOnes(t *testing.T) {
	t.Run("empty project", func(t *testing.T) {
		l := &openReqSrcLister{views: []delivery.RequestView{{Request: delivery.Request{ID: "r-1"}}}}
		src := supervisorOpenRequests{store: func() openRequestLister { return l }}
		lines, err := src.OpenRequests("")
		if !errors.Is(err, delivery.ErrRequestInput) {
			t.Fatalf("err = %v, want delivery.ErrRequestInput", err)
		}
		if len(lines) != 0 {
			t.Fatalf("lines = %v, want none", lines)
		}
		if l.calls != 0 {
			t.Fatalf("List calls = %d, want 0", l.calls)
		}
	})

	t.Run("store not open", func(t *testing.T) {
		src := supervisorOpenRequestSource(func() *delivery.Requests { return nil })
		lines, err := src.OpenRequests("p1")
		if !errors.Is(err, errOpenRequestsUnreadable) {
			t.Fatalf("err = %v, want errOpenRequestsUnreadable", err)
		}
		if len(lines) != 0 {
			t.Fatalf("lines = %v, want none", lines)
		}
	})

	t.Run("caller and filter", func(t *testing.T) {
		l := &openReqSrcLister{}
		src := supervisorOpenRequests{store: func() openRequestLister { return l }}
		if _, err := src.OpenRequests("p1"); err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if l.calls != 1 {
			t.Fatalf("List calls = %d, want 1", l.calls)
		}
		if want := (delivery.Caller{Kind: delivery.CallerDatawatch, Surface: delivery.SurfaceDaemon}); l.caller != want {
			t.Fatalf("caller = %+v, want %+v", l.caller, want)
		}
		if want := (delivery.RequestFilter{Role: delivery.RoleSupervisor, ScopeKind: delivery.ScopeProject, ScopeID: "p1"}); l.filter != want {
			t.Fatalf("filter = %+v, want %+v", l.filter, want)
		}
	})

	t.Run("list error", func(t *testing.T) {
		thatErr := errors.New("store failed")
		l := &openReqSrcLister{err: thatErr}
		src := supervisorOpenRequests{store: func() openRequestLister { return l }}
		lines, err := src.OpenRequests("p1")
		if !errors.Is(err, thatErr) {
			t.Fatalf("err = %v, want %v", err, thatErr)
		}
		if len(lines) != 0 {
			t.Fatalf("lines = %v, want none", lines)
		}
	})

	t.Run("closed skipped", func(t *testing.T) {
		states := []delivery.RequestState{delivery.StateWaiting, delivery.StateDelivered, delivery.StateAccepted, delivery.StateReported, delivery.StateDone, delivery.StateFailed, delivery.StateExpired, delivery.StateCancelled}
		views := make([]delivery.RequestView, 0, len(states))
		for i, st := range states {
			views = append(views, delivery.RequestView{Request: delivery.Request{ID: "r-" + strconv.Itoa(i+1), Kind: delivery.ReqAsk, State: st}})
		}
		l := &openReqSrcLister{views: views}
		src := supervisorOpenRequests{store: func() openRequestLister { return l }}
		lines, err := src.OpenRequests("p1")
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		want := []struct{ id, kind, state string }{
			{"r-1", "ask", "waiting"},
			{"r-2", "ask", "delivered"},
			{"r-3", "ask", "accepted"},
			{"r-4", "ask", "reported"},
		}
		if len(lines) != len(want) {
			t.Fatalf("lines = %v, want the four open ones", lines)
		}
		for i, w := range want {
			if lines[i].ID != w.id || lines[i].Kind != w.kind || lines[i].State != w.state {
				t.Fatalf("lines[%d] = %+v, want %+v", i, lines[i], w)
			}
		}
	})

	t.Run("line fields", func(t *testing.T) {
		l := &openReqSrcLister{views: []delivery.RequestView{
			{Request: delivery.Request{ID: "r-1", Kind: delivery.ReqWake, State: delivery.StateAccepted, ReasonCode: "unproven"}},
		}}
		src := supervisorOpenRequests{store: func() openRequestLister { return l }}
		lines, err := src.OpenRequests("p1")
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if len(lines) != 1 {
			t.Fatalf("lines = %v, want one", lines)
		}
		if lines[0] != (supervisorloop.OpenRequestLine{ID: "r-1", Kind: "wake", State: "accepted", Reason: "unproven"}) {
			t.Fatalf("line = %+v, want ID r-1, Kind wake, State accepted, Reason unproven", lines[0])
		}
	})

	t.Run("none open", func(t *testing.T) {
		l := &openReqSrcLister{}
		src := supervisorOpenRequests{store: func() openRequestLister { return l }}
		lines, err := src.OpenRequests("p1")
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if lines != nil {
			t.Fatalf("lines = %v, want none", lines)
		}
	})

	t.Run("every call", func(t *testing.T) {
		count := 0
		if count != 0 {
			t.Fatalf("count = %d before any call, want 0", count)
		}
		src := supervisorOpenRequestSource(func() *delivery.Requests { count++; return nil })
		for i := 0; i < 2; i++ {
			if _, err := src.OpenRequests("p1"); !errors.Is(err, errOpenRequestsUnreadable) {
				t.Fatalf("call %d: err = %v, want errOpenRequestsUnreadable", i+1, err)
			}
		}
		if count != 2 {
			t.Fatalf("count = %d after two calls, want 2", count)
		}
	})
}
