package reqsource

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/dmz006/datawatch/internal/delivery"
)

var ErrExitTargetGone = errors.New("the exit hook's notify target is not live; nothing was saved")

type ExitNotifyInput struct {
	HookID           string
	EndedSessionID   string
	EndedSessionName string
	Number           int
	TargetSessionID  string
	TargetLive       bool
	Message          string
}

type ExitNotifyCreator interface {
	Create(ctx context.Context, c delivery.Caller, in delivery.CreateInput) (delivery.RequestView, bool, error)
}

func BuildExitNotifyAsk(in ExitNotifyInput) (delivery.CreateInput, error) {
	if in.HookID == "" || in.EndedSessionID == "" || in.TargetSessionID == "" || in.Number < 1 {
		return delivery.CreateInput{}, fmt.Errorf("exit hook notify input: %w", delivery.ErrRequestInput)
	}
	if !in.TargetLive {
		return delivery.CreateInput{}, ErrExitTargetGone
	}
	key, err := delivery.OccurrenceKey("exit", in.HookID, in.EndedSessionID, strconv.Itoa(in.Number))
	if err != nil {
		return delivery.CreateInput{}, err
	}
	ask := in.Message
	if ask == "" {
		ask = fmt.Sprintf("[exit-hook] session %q exited unexpectedly", in.EndedSessionName)
	}
	return delivery.CreateInput{
		Kind:   delivery.ReqExitHook,
		Role:   delivery.RoleSession,
		Scope:  delivery.Scope{Kind: delivery.ScopeSession, ID: in.TargetSessionID},
		Key:    key,
		Source: delivery.SourceRef{Type: "exit_hook", ID: in.HookID},
		Content: delivery.RequestContent{
			Ask: ask,
		},
	}, nil
}

func FireExitNotifyAsk(ctx context.Context, c ExitNotifyCreator, in ExitNotifyInput, markFired func() error) (requestID string, created bool, err error) {
	inp, err := BuildExitNotifyAsk(in)
	if err != nil {
		return "", false, err
	}
	view, created, err := c.Create(ctx, delivery.Caller{Kind: delivery.CallerDatawatch, Surface: delivery.SurfaceDaemon}, inp)
	if err != nil {
		return "", false, err
	}
	// Saved before fired: the request exists even if markFired fails, and a
	// repeat finds it again.
	if err := markFired(); err != nil {
		return view.ID, created, err
	}
	return view.ID, created, nil
}
