package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/mergepipeline"
)

// gateProbeShip asks for the gate alone while the run is still pushing.
type gateProbeShip struct {
	*postShipSpyShip
	during error
}

func (s *gateProbeShip) Push(ctx context.Context, dir, branch, tag string) error {
	wait, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	done, err := daemonLandingGate.Alone(wait, false)
	if done != nil {
		done()
	}
	s.during = err
	return s.postShipSpyShip.Push(ctx, dir, branch, tag)
}

// Source: design read 2, section 1 change 4: "a deploy that restarts the daemon takes the gate alone".
func TestSupervisorLoopRunKeepsADeployOutUntilItEnds(t *testing.T) {
	repo := newPostShipRepo(t)
	_, mgr := liveAPIServer(t, repo)
	_, sel := eligibleSelection(t, mgr, repo)
	ship := &gateProbeShip{postShipSpyShip: &postShipSpyShip{}}
	if _, err := supervisorLoopMergeSelected(context.Background(), mgr, t.TempDir(),
		config.MergePipelineConfig{VersionFiles: isolateVersionFiles}, sel,
		func(r *mergepipeline.Runner) { r.Ship = ship }); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(ship.during, context.DeadlineExceeded) {
		t.Errorf("a deploy asked during the loop's push got %v, want it to wait (calls %v)", ship.during, ship.calls)
	}
	if daemonLandingGate.Busy() {
		t.Error("the pass ended with the gate still held")
	}
}
