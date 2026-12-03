package reqsource

import (
	"context"

	"github.com/dmz006/datawatch/internal/delivery"
)

type AnswerAskInput struct {
	QuestionID, AnswerID string
	Role                 delivery.Role
	Scope                delivery.Scope
	Line                 string // the exact answer line the asker should have got
}

type AnswerAskCreator interface {
	Create(ctx context.Context, c delivery.Caller, in delivery.CreateInput) (delivery.RequestView, bool, error)
}

func BuildAnswerAsk(in AnswerAskInput) (delivery.CreateInput, error) {
	if in.QuestionID == "" || in.AnswerID == "" || in.Role == "" || in.Scope.ID == "" || in.Line == "" {
		return delivery.CreateInput{}, delivery.ErrRequestInput
	}
	if err := delivery.CheckScopeID(in.Scope.ID); err != nil {
		return delivery.CreateInput{}, err
	}
	key, err := delivery.OccurrenceKey("answer", in.QuestionID, in.AnswerID)
	if err != nil {
		return delivery.CreateInput{}, err
	}
	return delivery.CreateInput{
		Kind:    delivery.ReqAnswer,
		Role:    in.Role,
		Scope:   in.Scope,
		Key:     key,
		Source:  delivery.SourceRef{Type: "question", ID: in.QuestionID},
		Content: delivery.RequestContent{Ask: in.Line},
	}, nil
}

func SaveAnswerAsk(ctx context.Context, c AnswerAskCreator, in AnswerAskInput) (string, bool, error) {
	inp, err := BuildAnswerAsk(in)
	if err != nil {
		return "", false, err
	}
	view, created, err := c.Create(ctx, delivery.Caller{Kind: delivery.CallerDatawatch, Surface: delivery.SurfaceDaemon}, inp)
	return view.ID, created, err
}
