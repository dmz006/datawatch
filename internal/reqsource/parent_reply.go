package reqsource

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dmz006/datawatch/internal/delivery"
)

var ErrNoParentRole = errors.New("the parent session is gone and held no role; nothing was saved")

type ParentRole struct {
	Role  delivery.Role
	Scope delivery.Scope
}

type ParentReplyInput struct {
	MessageID, ChildSessionID, ParentSessionID string
	ParentLive                                 bool
	ParentRole                                 *ParentRole
	Text                                       string
}

type ParentReplyCreator interface {
	Create(ctx context.Context, c delivery.Caller, in delivery.CreateInput) (delivery.RequestView, bool, error)
}

func BuildParentReply(in ParentReplyInput) (delivery.CreateInput, error) {
	var missing []string
	if in.MessageID == "" {
		missing = append(missing, "MessageID")
	}
	if in.ChildSessionID == "" {
		missing = append(missing, "ChildSessionID")
	}
	if in.ParentSessionID == "" {
		missing = append(missing, "ParentSessionID")
	}
	if in.Text == "" {
		missing = append(missing, "Text")
	}
	if len(missing) > 0 {
		return delivery.CreateInput{}, errors.Join(delivery.ErrRequestInput, fmt.Errorf("missing %s", strings.Join(missing, ", ")))
	}

	role, scope := delivery.RoleSession, delivery.Scope{Kind: delivery.ScopeSession, ID: in.ParentSessionID}
	if !in.ParentLive {
		if in.ParentRole == nil {
			return delivery.CreateInput{}, ErrNoParentRole
		}
		role, scope = in.ParentRole.Role, in.ParentRole.Scope
	}

	key, err := delivery.OccurrenceKey("reply", in.MessageID)
	if err != nil {
		return delivery.CreateInput{}, err
	}
	return delivery.CreateInput{
		Kind:   delivery.ReqParentReply,
		Role:   role,
		Scope:  scope,
		Key:    key,
		Source: delivery.SourceRef{Type: "reply", ID: in.MessageID},
		Content: delivery.RequestContent{
			Ask:    in.Text,
			Params: map[string]string{"from": in.ChildSessionID},
		},
	}, nil
}

func SaveParentReply(ctx context.Context, c ParentReplyCreator, in ParentReplyInput) (requestID string, created bool, err error) {
	build, err := BuildParentReply(in)
	if err != nil {
		return "", false, err
	}
	view, created, err := c.Create(ctx, delivery.Caller{Kind: delivery.CallerDatawatch, Surface: delivery.SurfaceDaemon}, build)
	if err != nil {
		return "", false, err
	}
	return view.Request.ID, created, nil
}

func ParentReplySavedText(requestID string) string {
	return "Saved as datawatch request " + requestID + ". The parent has not received it yet: it counts only when the holder takes it."
}
