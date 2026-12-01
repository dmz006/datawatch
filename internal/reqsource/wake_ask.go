package reqsource

import (
	"context"
	"fmt"
	"strings"

	"github.com/dmz006/datawatch/internal/delivery"
)

type WakeAskInput struct {
	ProjectID   string
	Kind        string // event kind, e.g. "task.failed"
	AutomatonID string // may be empty
	TaskID      string // may be empty; needs AutomatonID
	Holds       bool
	Lines       []string // human lines of the event; may hold free text
	Forwarded   bool     // the event came from another computer
}

type WakeObserver interface {
	Observe(ctx context.Context, cond delivery.Condition) (delivery.RequestView, bool, error)
}

func BuildWakeCondition(in WakeAskInput) (delivery.Condition, error) {
	if in.Forwarded {
		return delivery.Condition{}, fmt.Errorf("wake condition: forwarded event: %w", delivery.ErrCrossHost)
	}
	if in.ProjectID == "" {
		return delivery.Condition{}, fmt.Errorf("wake condition: missing ProjectID: %w", delivery.ErrRequestInput)
	}
	if in.Kind == "" {
		return delivery.Condition{}, fmt.Errorf("wake condition: missing Kind: %w", delivery.ErrRequestInput)
	}
	if in.TaskID != "" && in.AutomatonID == "" {
		return delivery.Condition{}, fmt.Errorf("wake condition: TaskID requires AutomatonID: %w", delivery.ErrRequestInput)
	}
	if err := delivery.CheckScopeID(in.ProjectID); err != nil {
		return delivery.Condition{}, fmt.Errorf("wake condition: %w", err)
	}
	parts := []string{in.ProjectID, in.Kind}
	if in.AutomatonID != "" {
		parts = append(parts, in.AutomatonID)
	}
	if in.TaskID != "" {
		parts = append(parts, in.TaskID)
	}
	id, err := delivery.OccurrenceKey("wake", parts...)
	if err != nil {
		return delivery.Condition{}, fmt.Errorf("wake condition: %w", err)
	}
	sourceID := in.AutomatonID
	if sourceID == "" {
		sourceID = in.ProjectID
	}
	return delivery.Condition{
		ID:    id,
		Holds: in.Holds,
		Request: func(n int) delivery.CreateInput {
			ask := in.Kind
			if len(in.Lines) > 0 {
				ask = strings.Join(in.Lines, "; ")
			}
			return delivery.CreateInput{
				Kind:   delivery.ReqWake,
				Role:   delivery.RoleSupervisor,
				Scope:  delivery.Scope{Kind: delivery.ScopeProject, ID: in.ProjectID},
				Key:    id,
				Source: delivery.SourceRef{Type: "wake", ID: sourceID},
				Content: delivery.RequestContent{
					Ask: "supervisor wake: " + ask,
				},
			}
		},
	}, nil
}

func ObserveWake(ctx context.Context, o WakeObserver, in WakeAskInput) (string, bool, error) {
	cond, err := BuildWakeCondition(in)
	if err != nil {
		return "", false, err
	}
	view, created, err := o.Observe(ctx, cond)
	if err != nil {
		return "", false, fmt.Errorf("observe wake: %w", err)
	}
	if !created {
		return "", false, nil
	}
	return view.ID, true, nil
}
