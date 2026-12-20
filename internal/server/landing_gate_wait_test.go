package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/mergepipeline"
	"github.com/dmz006/datawatch/internal/pause"
)

// Source: design read 2, section 1 change 4: only a deploy keeps new runs out, so one that gave up keeps nothing out.
func TestAbandonedDeployDoesNotHoldLandingsOut(t *testing.T) {
	var g landingGate
	landing, ok := g.TryShared()
	if !ok {
		t.Fatal("the gate is not free")
	}
	defer landing.Release()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := g.Alone(ctx, true); err == nil {
		t.Fatal("the deploy must give up while a landing runs")
	}
	next, ok := g.TryShared()
	if !ok {
		t.Fatal("no deploy is left, but another landing is kept out")
	}
	next.Release()
}

// Source: docs/howto/pause-new-work.md "A merge run or a deploy run you ask for is refused with 409" and the merge run switch.
func TestWaitingDeployChecksThePauseAndTheSwitchAgain(t *testing.T) {
	for name, c := range map[string]struct {
		change func(t *testing.T, s *Server)
		code   int
	}{
		"paused": {func(t *testing.T, s *Server) {
			if _, err := s.pauseStore.Pause(pause.ScopeGlobal, "", "stop", "operator"); err != nil {
				t.Fatal(err)
			}
		}, http.StatusConflict},
		"switched off": {func(_ *testing.T, s *Server) { s.cfg.Autonomous.MergeDeployRunEnabled = false }, http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			ship := newGateShip()
			s, _, own, _, _, _ := twoProjectServer(t, ship)
			ps, err := pause.Open(filepath.Join(t.TempDir(), "pause.json"), false, nil)
			if err != nil {
				t.Fatal(err)
			}
			s.SetPause(ps)
			release := make(chan struct{})
			ship.holdFirst = release
			landed := make(chan *httptest.ResponseRecorder, 1)
			go func() { landed <- landOnce(s, own) }()
			landingWaitFor(t, "the landing at its push", func() bool { return ship.total.Load() == 1 })
			deployed := make(chan *httptest.ResponseRecorder, 1)
			go func() { deployed <- deployReq(s, s.handleAutonomousDeployRun, http.MethodPost) }()
			landingWaitFor(t, "the deploy to wait", func() bool { return daemonLandingGate.deploys.Load() == 1 })
			c.change(t, s)
			close(release)
			<-landed
			if rec := <-deployed; rec.Code != c.code {
				t.Errorf("deploy = %d %s, want %d", rec.Code, rec.Body, c.code)
			}
		})
	}
}

// Source: docs/howto/merge-pipeline.md, the merge run switch also holds a run under way.
func TestOwnDeployStepAsksAgainAfterItsWait(t *testing.T) {
	hold, ok := daemonLandingGate.TryShared()
	if !ok {
		t.Fatal("the gate is not free")
	}
	r := &mergepipeline.Runner{}
	withMergeSwitch(func() bool { return false })(r)
	withDeployAfterLanding(hold)(r)
	if _, err := r.BeforeDeploy(context.Background()); err == nil || !strings.Contains(err.Error(), "no longer allowed") {
		t.Fatalf("BeforeDeploy = %v, want a refusal", err)
	}
	if daemonLandingGate.Busy() {
		t.Error("a refused deploy step still holds the gate")
	}
}
