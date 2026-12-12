package server

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/dmz006/datawatch/internal/mergepipeline"
)

// landingGate lets many projects land at once and keeps a daemon restart out
// of every landing; each project's saved lock still keeps its own runs apart.
type landingGate struct {
	mu       sync.Mutex
	changed  chan struct{}
	alone    bool
	landings atomic.Int32
	deploys  atomic.Int32
}

var daemonLandingGate landingGate

var errDeployRunning = errors.New("a deploy is already running")

// landingHold is one landing's shared hold; Release may be called twice.
type landingHold struct {
	g    *landingGate
	once sync.Once
}

func (h *landingHold) Release() {
	h.once.Do(func() {
		h.g.mu.Lock()
		defer h.g.mu.Unlock()
		h.g.landings.Add(-1)
		h.g.wake()
	})
}

// next closes at the gate's next change. The caller holds g.mu.
func (g *landingGate) next() <-chan struct{} {
	if g.changed == nil {
		g.changed = make(chan struct{})
	}
	return g.changed
}

func (g *landingGate) wake() {
	if g.changed != nil {
		close(g.changed)
		g.changed = nil
	}
}

func (g *landingGate) shared() (*landingHold, <-chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.deploys.Load() > 0 {
		return nil, g.next()
	}
	g.landings.Add(1)
	return &landingHold{g: g}, nil
}

// TryShared takes a shared hold now, or reports false while a deploy holds or
// waits for the gate.
func (g *landingGate) TryShared() (*landingHold, bool) {
	h, _ := g.shared()
	return h, h != nil
}

func (g *landingGate) Shared(ctx context.Context) (*landingHold, error) {
	for {
		h, changed := g.shared()
		if h != nil {
			return h, nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Alone waits until no landing holds the gate, then keeps landings out until
// the returned function is called; refuseIfDeploying refuses a second deploy.
func (g *landingGate) Alone(ctx context.Context, refuseIfDeploying bool) (func(), error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if refuseIfDeploying && g.deploys.Load() > 0 {
		return nil, errDeployRunning
	}
	g.deploys.Add(1)
	for g.alone || g.landings.Load() > 0 {
		changed := g.next()
		g.mu.Unlock()
		select {
		case <-changed:
			g.mu.Lock()
		case <-ctx.Done():
			g.mu.Lock()
			g.deploys.Add(-1)
			g.wake()
			return nil, ctx.Err()
		}
	}
	g.alone = true
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.alone = false
			g.deploys.Add(-1)
			g.wake()
		})
	}, nil
}

func (g *landingGate) Busy() bool {
	return g.landings.Load() > 0 || g.deploys.Load() > 0
}

// withDeployAfterLanding makes a run's deploy step give up its shared hold and
// take the gate alone, so no restart cuts across another landing.
func withDeployAfterLanding(hold *landingHold) mergeRunnerOption {
	return func(r *mergepipeline.Runner) {
		r.BeforeDeploy = func(ctx context.Context) (func(), error) {
			hold.Release()
			done, err := daemonLandingGate.Alone(ctx, false)
			if err != nil || r.StillAllowed == nil {
				return done, err
			}
			// The switch or the pause may have changed during the wait.
			if err := r.StillAllowed(ctx); err != nil {
				done()
				return nil, fmt.Errorf("deploy is no longer allowed: %w", err)
			}
			return done, nil
		}
	}
}
