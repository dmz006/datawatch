package reqsource

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/acceptance"
	"github.com/dmz006/datawatch/internal/delivery"
)

var ErrNoStartLimit = errors.New("no supervisor start limit is passed in; nothing was started")

type HolderDefinition struct {
	Family string
	Model  string
}

type HolderFactsReader interface {
	HolderFacts(ctx context.Context, scope delivery.Scope) (acceptance.SupervisorFacts, HolderDefinition, error)
}

type HolderStartCounter interface {
	Count(ctx context.Context, scope delivery.Scope) (int, error)
	Add(ctx context.Context, scope delivery.Scope) error
}

type HolderStartDeps struct {
	Facts     HolderFactsReader
	Starts    HolderStartCounter
	MaxStarts func() int
	Launch    func(ctx context.Context, scope delivery.Scope, def HolderDefinition) (sessionID string, err error)
	GiveRole  func(ctx context.Context, scope delivery.Scope, sessionID string) error
	Note      func(scope delivery.Scope, reason string)
}

type HolderStart struct {
	deps     HolderStartDeps
	mu       sync.Mutex
	inFlight map[string]bool
	running  sync.WaitGroup
}

var _ delivery.HolderStarter = (*HolderStart)(nil)

func NewHolderStart(deps HolderStartDeps) *HolderStart {
	return &HolderStart{deps: deps, inFlight: map[string]bool{}}
}

func (s *HolderStart) Wait() { s.running.Wait() }

// StartHolder runs under the request store's operation lock: what it calls before returning
// (Facts, Starts, MaxStarts, Note) must not call RequestService or RequestDaemon.
func (s *HolderStart) StartHolder(ctx context.Context, role delivery.Role, scope delivery.Scope) (bool, error) {
	if role != delivery.RoleSupervisor || scope.Kind != delivery.ScopeProject {
		return false, nil
	}
	claimed := s.claim(scope.ID)
	def, start, err := s.admit(ctx, scope, !claimed)
	if !start {
		if claimed {
			s.release(scope.ID)
		}
		return false, err
	}
	s.running.Add(1)
	go s.launch(context.WithoutCancel(ctx), scope, def)
	return true, nil
}

func (s *HolderStart) admit(ctx context.Context, scope delivery.Scope, inProgress bool) (HolderDefinition, bool, error) {
	cannotTell := func(what string, err error) (HolderDefinition, bool, error) {
		s.deps.Note(scope, "no supervisor start, cannot tell: "+what)
		return HolderDefinition{}, false, fmt.Errorf("supervisor start: %s: %w", what, err)
	}
	facts, def, err := s.deps.Facts.HolderFacts(ctx, scope)
	if err != nil {
		return cannotTell("the facts could not be read", err)
	}
	starts, err := s.deps.Starts.Count(ctx, scope)
	if err != nil {
		return cannotTell("the start count could not be read", err)
	}
	// RouteGaps reads zero as its own default, which nobody chose as the start limit.
	limit := s.deps.MaxStarts()
	if limit <= 0 {
		return cannotTell("no start limit", ErrNoStartLimit)
	}
	facts.Holder, facts.StartInProgress, facts.Starts = "", inProgress, starts
	route := acceptance.RouteGaps(nil, []acceptance.Gap{{Code: "no_holder"}}, facts,
		acceptance.GapSettings{MaxStarts: limit}, time.Now())
	if route.Action != acceptance.RouteStart {
		s.deps.Note(scope, route.Reason)
		return HolderDefinition{}, false, nil
	}
	if !delivery.PolicyFor(def.Family).Proven {
		s.deps.Note(scope, "no supervisor start: its worker family has no proven take")
		return HolderDefinition{}, false, nil
	}
	if err := s.deps.Starts.Add(ctx, scope); err != nil {
		return cannotTell("the start count could not be saved", err)
	}
	return def, true, nil
}

func (s *HolderStart) launch(ctx context.Context, scope delivery.Scope, def HolderDefinition) {
	defer s.running.Done()
	defer s.release(scope.ID)
	sessionID, err := s.deps.Launch(ctx, scope, def)
	if err != nil {
		s.deps.Note(scope, "the supervisor launch failed")
		return
	}
	if err := s.deps.GiveRole(ctx, scope, sessionID); err != nil {
		s.deps.Note(scope, "session "+sessionID+" was launched but not given the role")
	}
}

func (s *HolderStart) claim(projectID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inFlight[projectID] {
		return false
	}
	s.inFlight[projectID] = true
	return true
}

func (s *HolderStart) release(projectID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.inFlight, projectID)
}
