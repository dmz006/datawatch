package reqsource

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/dmz006/datawatch/internal/delivery"
)

var ErrBugNoProject = errors.New("the bug has no linked project; nothing was saved")

type BugAskInput struct {
	IntakeRecordID string
	Number         int
	ProjectID      string
	ProjectDir     string
	Title, Summary string
	// Role receives the request; empty is the supervisor, until the doer takes bugs.
	Role delivery.Role
}

type BugAskCreator interface {
	Create(ctx context.Context, c delivery.Caller, in delivery.CreateInput) (delivery.RequestView, bool, error)
}

func BuildBugAsk(in BugAskInput) (delivery.CreateInput, error) {
	if in.ProjectID == "" {
		return delivery.CreateInput{}, ErrBugNoProject
	}
	if in.IntakeRecordID == "" {
		return delivery.CreateInput{}, fmt.Errorf("%w: the bug has no intake record id", delivery.ErrRequestInput)
	}
	if in.Number < 1 {
		return delivery.CreateInput{}, fmt.Errorf("%w: the bug occurrence number must be at least 1", delivery.ErrRequestInput)
	}
	if err := delivery.CheckScopeID(in.ProjectID); err != nil {
		return delivery.CreateInput{}, fmt.Errorf("%w: %v", delivery.ErrRequestInput, err)
	}
	key, err := delivery.OccurrenceKey("bug", in.IntakeRecordID, strconv.Itoa(in.Number))
	if err != nil {
		return delivery.CreateInput{}, fmt.Errorf("%w: %v", delivery.ErrRequestInput, err)
	}
	role := in.Role
	if role == "" {
		role = delivery.RoleSupervisor
	}
	return delivery.CreateInput{
		Kind:   delivery.ReqBug,
		Role:   role,
		Scope:  delivery.Scope{Kind: delivery.ScopeProject, ID: in.ProjectID},
		Key:    key,
		Source: delivery.SourceRef{Type: "bug", ID: in.IntakeRecordID},
		Content: delivery.RequestContent{
			Ask:        "Act on the bug filed as Automaton " + in.IntakeRecordID + ".",
			Detail:     in.Title + "\n\n" + in.Summary,
			ProjectDir: in.ProjectDir,
		},
	}, nil
}

func SaveBugAsk(ctx context.Context, c BugAskCreator, in BugAskInput) (requestID string, created bool, err error) {
	inp, err := BuildBugAsk(in)
	if err != nil {
		return "", false, err
	}
	view, created, err := c.Create(ctx, delivery.Caller{Kind: delivery.CallerDatawatch, Surface: delivery.SurfaceDaemon}, inp)
	if err != nil {
		return "", false, err
	}
	return view.ID, created, nil
}
