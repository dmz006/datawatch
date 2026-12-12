package main

import (
	"context"
	"log"
	"strconv"
	"sync"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/supervisorloop"
)

// shadowDoers stands in for the doer request store at record only: the real one
// saves each episode through Requests.Observe, and nothing may be saved here.
type shadowDoers struct {
	to      *shadowRequests
	scope   func(subject string) delivery.Scope
	mu      sync.Mutex
	holds   map[string]bool
	episode map[string]int
}

var _ supervisorloop.DoerRequests = (*shadowDoers)(nil)

func (s *shadowDoers) OpenFor(context.Context, string) (bool, error) { return false, nil }

func (s *shadowDoers) Create(ctx context.Context, _ string, f supervisorloop.DoerFinding) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.holds[f.Key] {
		return "", nil
	}
	n := s.episode[f.Key] + 1
	key, err := delivery.OccurrenceKey("finding", delivery.KeyHash(f.Key)[:32], strconv.Itoa(n))
	if err != nil {
		return "", err
	}
	v, created, err := s.to.Create(ctx, delivery.Caller{Kind: delivery.CallerDatawatch, Surface: delivery.SurfaceDaemon},
		delivery.CreateInput{
			Kind: delivery.ReqAsk, Role: bugRequestRole, Scope: s.scope(f.Subject), Key: key,
			Content: delivery.RequestContent{Ask: "doer for finding " + f.Kind + ": " + f.Detail},
		})
	if err != nil {
		return "", err
	}
	s.holds[f.Key], s.episode[f.Key] = true, n
	if !created {
		return "", nil
	}
	return v.ID, nil
}

func (s *shadowDoers) Release(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holds[key] = false
	return nil
}

// Provisional until the trust level is raised: a finding about an Automaton has
// its project's scope; a node, lane, CI run or checkout has this computer's.
func doerScope(m *autonomouspkg.Manager, host string) func(string) delivery.Scope {
	return func(subject string) delivery.Scope {
		if _, ok := m.Store().GetPRD(subject); ok {
			if project, _ := m.EffectiveProject(subject); project != "" {
				return delivery.Scope{Kind: delivery.ScopeProject, ID: project}
			}
		}
		return delivery.Scope{Kind: delivery.ScopeHost, ID: host}
	}
}

func wireDoerRequests(m *autonomouspkg.Manager, to *shadowRequests, host string) {
	doers := &shadowDoers{to: to, scope: doerScope(m, host), holds: map[string]bool{}, episode: map[string]int{}}
	m.SetSupervisorWatchDoer(doers, func(d supervisorloop.DoerDecision) {
		log.Printf("[doer] shadow: would start a doer for finding %q (request %s)", d.FindingKey, d.RequestID)
	})
}
