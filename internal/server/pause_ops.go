package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/dmz006/datawatch/internal/ops"
	"github.com/dmz006/datawatch/internal/pause"
)

// pauseOpError gives a refusal from the pause store the status the hand-written route gave it.
type pauseOpError struct {
	err    error
	status int
}

func (e pauseOpError) Error() string   { return e.err.Error() }
func (e pauseOpError) Unwrap() error   { return e.err }
func (e pauseOpError) HTTPStatus() int { return e.status }

var errPauseUnavailable = errors.New("pause is not available")

func pauseOpStatus(err error) int {
	switch {
	case errors.Is(err, errPauseUnavailable):
		return http.StatusServiceUnavailable
	case errors.Is(err, pause.ErrNotOperator):
		return http.StatusForbidden
	case errors.Is(err, pause.ErrReasonRequired), errors.Is(err, pause.ErrProjectRequired), errors.Is(err, pause.ErrBadScope):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

// bindPauseOperations puts the pause definitions in the registry with their handlers, once the daemon has a store.
func (s *HTTPServer) bindPauseOperations() {
	for _, def := range pause.Operations() {
		if _, done := s.operations.Get(def.ID); done {
			continue
		}
		// A bad definition is a mistake in the source that every start would hit.
		if err := s.operations.Register(def); err != nil {
			panic(err)
		}
	}
	if err := s.operations.Bind(pause.SetDefinition().ID, s.api.pauseSetHandler); err != nil {
		panic(err)
	}
}

func (s *Server) pauseSetHandler(ctx context.Context, _ ops.Call, in any) (any, error) {
	given := in.(pause.SetInput)
	out, err := s.pauseSet(ctx, pauseRequest{
		Scope: given.Scope, Project: given.Project, Reason: given.Reason, Actor: given.ClaimedActor(),
		Peers: given.Peers, AllPeers: given.AllPeers,
	})
	if err != nil {
		return nil, pauseOpError{err, pauseOpStatus(err)}
	}
	return out, nil
}

// pauseSet pauses work here and sends the pause to the peers the request names; the hand route and the definition share it.
func (s *Server) pauseSet(ctx context.Context, req pauseRequest) (pauseResponse, error) {
	if s.pauseStore == nil {
		return pauseResponse{}, errPauseUnavailable
	}
	actor := s.pauseActor(ctx, req.Actor)
	if _, err := s.pauseStore.Pause(pause.Scope(req.Scope), s.resolvePauseProject(req.Project), req.Reason, actor); err != nil {
		return pauseResponse{}, err
	}
	out := s.pauseState()
	out.Peers = s.pauseSendToPeers(ctx, req, "/api/pause", pauseRequest{
		Scope: req.Scope, Project: s.resolvePauseProject(req.Project), Reason: req.Reason,
	})
	return out, nil
}
