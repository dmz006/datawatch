package server

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/dmz006/datawatch/internal/mergepipeline"
)

// landingGate lets many projects land at once and keeps a daemon restart out
// of every landing; each project's saved lock still keeps its own runs apart.
type landingGate struct {
	mu       sync.RWMutex
	landings atomic.Int32
	deploys  atomic.Int32
}

// daemonLandingGate is the one gate of this daemon.
var daemonLandingGate landingGate

var errDeployRunning = errors.New("a deploy is already running")

// landingHold is one landing's shared hold; Release may be called twice.
type landingHold struct {
	g    *landingGate
	once sync.Once
}

// Release gives the shared hold back.
func (h *landingHold) Release() {
	h.once.Do(func() {
		h.g.landings.Add(-1)
		h.g.mu.RUnlock()
	})
}

// TryShared takes a shared hold now, or reports false while a deploy holds or
// waits for the gate.
func (g *landingGate) TryShared() (*landingHold, bool) {
	if !g.mu.TryRLock() {
		return nil, false
	}
	g.landings.Add(1)
	return &landingHold{g: g}, true
}

// Shared waits for a shared hold until ctx ends.
func (g *landingGate) Shared(ctx context.Context) (*landingHold, error) {
	if h, ok := g.TryShared(); ok {
		return h, nil
	}
	got := make(chan struct{})
	go func() {
		g.mu.RLock()
		close(got)
	}()
	select {
	case <-got:
		g.landings.Add(1)
		return &landingHold{g: g}, nil
	case <-ctx.Done():
		go func() {
			<-got
			g.mu.RUnlock()
		}()
		return nil, ctx.Err()
	}
}

// Alone waits until no landing holds the gate, then keeps landings out until
// the returned function is called; refuseIfDeploying refuses a second deploy.
func (g *landingGate) Alone(ctx context.Context, refuseIfDeploying bool) (func(), error) {
	if g.deploys.Add(1) > 1 && refuseIfDeploying {
		g.deploys.Add(-1)
		return nil, errDeployRunning
	}
	got := make(chan struct{})
	go func() {
		g.mu.Lock()
		close(got)
	}()
	select {
	case <-got:
	case <-ctx.Done():
		go func() {
			<-got
			g.mu.Unlock()
		}()
		g.deploys.Add(-1)
		return nil, ctx.Err()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			g.deploys.Add(-1)
			g.mu.Unlock()
		})
	}, nil
}

// Busy reports a landing running or a deploy running or waiting.
func (g *landingGate) Busy() bool {
	return g.landings.Load() > 0 || g.deploys.Load() > 0
}

// withDeployAfterLanding makes a run's deploy step give up its shared hold and
// take the gate alone, so no restart cuts across another landing.
func withDeployAfterLanding(hold *landingHold) mergeRunnerOption {
	return func(r *mergepipeline.Runner) {
		r.BeforeDeploy = func(ctx context.Context) (func(), error) {
			hold.Release()
			return daemonLandingGate.Alone(ctx, false)
		}
	}
}
