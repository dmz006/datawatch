package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/supervisorloop"
)

type openRequestLister interface {
	List(ctx context.Context, c delivery.Caller, f delivery.RequestFilter) ([]delivery.RequestView, error)
}

var errOpenRequestsUnreadable = errors.New("the request store is not open")

type supervisorOpenRequests struct{ store func() openRequestLister }

func (s supervisorOpenRequests) OpenRequests(project string) ([]supervisorloop.OpenRequestLine, error) {
	if project == "" {
		return nil, fmt.Errorf("%w: project is required", delivery.ErrRequestInput)
	}
	l := s.store()
	if l == nil {
		return nil, errOpenRequestsUnreadable
	}
	views, err := l.List(context.Background(),
		delivery.Caller{Kind: delivery.CallerDatawatch, Surface: delivery.SurfaceDaemon},
		delivery.RequestFilter{Role: delivery.RoleSupervisor, ScopeKind: delivery.ScopeProject, ScopeID: project})
	if err != nil {
		return nil, err
	}
	var lines []supervisorloop.OpenRequestLine
	for _, v := range views {
		if v.State.Closed() {
			continue
		}
		lines = append(lines, supervisorloop.OpenRequestLine{
			ID:     v.ID,
			Kind:   string(v.Kind),
			State:  string(v.State),
			Reason: v.ReasonCode,
		})
	}
	return lines, nil
}

// supervisorOpenRequestSource makes a nil *delivery.Requests a nil
// openRequestLister; a nil pointer inside an interface is not == nil.
func supervisorOpenRequestSource(store func() *delivery.Requests) supervisorloop.OpenRequestSource {
	return supervisorOpenRequests{store: func() openRequestLister {
		s := store()
		if s == nil {
			return nil
		}
		return s
	}}
}
