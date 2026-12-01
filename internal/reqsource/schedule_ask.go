package reqsource

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/dmz006/datawatch/internal/delivery"
)

type ScheduleAskInput struct {
	ScheduleID string
	Slot       time.Time
	Role       delivery.Role
	Scope      delivery.Scope
	Text       string
}

type ScheduleAskCreator interface {
	Create(ctx context.Context, c delivery.Caller, in delivery.CreateInput) (delivery.RequestView, bool, error)
}

func BuildScheduleAsk(in ScheduleAskInput) (delivery.CreateInput, error) {
	if in.ScheduleID == "" || in.Role == "" || in.Text == "" || in.Slot.IsZero() {
		return delivery.CreateInput{}, fmt.Errorf(
			"%w: a schedule ID, a role, the text and the slot are all needed", delivery.ErrRequestInput)
	}
	if err := delivery.CheckScopeID(in.Scope.ID); err != nil {
		return delivery.CreateInput{}, err
	}
	key, err := delivery.OccurrenceKey("schedule", in.ScheduleID, strconv.FormatInt(in.Slot.Unix(), 10))
	if err != nil {
		return delivery.CreateInput{}, err
	}
	return delivery.CreateInput{
		Kind:    delivery.ReqScheduleAsk,
		Role:    in.Role,
		Scope:   in.Scope,
		Key:     key,
		Source:  delivery.SourceRef{Type: "schedule", ID: in.ScheduleID},
		Content: delivery.RequestContent{Ask: in.Text},
	}, nil
}

func FireScheduleAsk(ctx context.Context, c ScheduleAskCreator, in ScheduleAskInput, advance func() error) (string, bool, error) {
	inp, err := BuildScheduleAsk(in)
	if err != nil {
		return "", false, err
	}
	v, created, err := c.Create(ctx, delivery.Caller{Kind: delivery.CallerDatawatch, Surface: delivery.SurfaceDaemon}, inp)
	if err != nil {
		return v.ID, created, err
	}
	if err := advance(); err != nil {
		return v.ID, created, err
	}
	return v.ID, created, nil
}
