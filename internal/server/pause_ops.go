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
	for id, handler := range map[string]ops.Handler{
		pause.SetDefinition().ID:    s.api.pauseSetHandler,
		pause.StatusDefinition().ID: s.api.pauseStatusHandler,
		pause.ResumeDefinition().ID: s.api.pauseResumeHandler,
	} {
		if err := s.operations.Bind(id, handler); err != nil {
			panic(err)
		}
	}
}

func (s *Server) pauseStatusHandler(ctx context.Context, _ ops.Call, in any) (any, error) {
	out, err := s.pauseStatus(ctx, in.(pause.StatusInput).Peers)
	if err != nil {
		return nil, pauseOpError{err, pauseOpStatus(err)}
	}
	return out, nil
}

func (s *Server) pauseResumeHandler(ctx context.Context, _ ops.Call, in any) (any, error) {
	given := in.(pause.ResumeInput)
	out, err := s.pauseResume(ctx, opsRequest(ctx), pauseRequest{
		Scope: given.Scope, Project: given.Project, Note: given.Note, Actor: given.ClaimedActor(),
		All: given.All, Peers: given.Peers, AllPeers: given.AllPeers,
	})
	if err != nil {
		return nil, pauseOpError{err, pauseOpStatus(err)}
	}
	return out, nil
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

// the hand route and the definition share it.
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

// pauseStatus reads the pause state here, and each peer's when asked; the hand route and the definition share it.
func (s *Server) pauseStatus(ctx context.Context, peers bool) (pauseResponse, error) {
	if s.pauseStore == nil {
		return pauseResponse{}, errPauseUnavailable
	}
	out := s.pauseState()
	if peers {
		out.Peers = s.pausePeerCall(ctx, s.federationTargets(), http.MethodGet, "/api/pause", nil)
	}
	return out, nil
}

// pauseResume clears pauses here and sends the resume to the peers the request names; r is nil when no web request is behind the call.
func (s *Server) pauseResume(ctx context.Context, r *http.Request, req pauseRequest) (pauseResponse, error) {
	if s.pauseStore == nil {
		return pauseResponse{}, errPauseUnavailable
	}
	actor := s.pauseActor(ctx, req.Actor)
	var cleared int
	if req.All {
		n, err := s.pauseStore.ResumeAll(actor, req.Note)
		if err != nil {
			return pauseResponse{}, err
		}
		cleared = n
	} else {
		ok, err := s.pauseStore.Resume(pause.Scope(req.Scope), s.resolvePauseProject(req.Project), actor, req.Note)
		if err != nil {
			return pauseResponse{}, err
		}
		if ok {
			cleared = 1
		}
	}
	if cleared > 0 && r != nil {
		s.noteSafeguardAction(r, safeguardEvent{
			Action: safeguardPauseResume, Target: pauseResumeTarget(req), Actor: actor, Claimed: req.Actor, Reason: req.Note,
		})
	}
	if cleared > 0 {
		if sw, ok := s.autonomousMgr.(interface{ SweepAfterPauseLift() }); ok {
			sw.SweepAfterPauseLift()
		}
	}
	out := s.pauseState()
	out.Cleared = cleared
	out.Peers = s.pauseSendToPeers(ctx, req, "/api/pause/resume", pauseRequest{
		Scope: req.Scope, Project: s.resolvePauseProject(req.Project), Note: req.Note, All: req.All,
	})
	return out, nil
}
