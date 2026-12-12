package server

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
)

// Source: docs/howto/merge-pipeline.md "Projects land independently": the last step of a run's own pipeline waits for every other landing.
func TestOwnDeployStepOfARunWaitsForOtherLandings(t *testing.T) {
	ship := newGateShip()
	s, _, own, second, _, _ := twoProjectServer(t, ship)
	release := make(chan struct{})
	ship.holdFirst = release
	landed := make(chan *httptest.ResponseRecorder, 2)
	go func() { landed <- landOnce(s, own) }()
	landingWaitFor(t, "the first landing at its push", func() bool { return ship.total.Load() == 1 })
	go func() { landed <- landOnce(s, second) }()
	time.Sleep(time.Second)
	early := ship.deploys.Load()
	close(release)
	<-landed
	<-landed
	if early != 0 || ship.deploys.Load() != 2 {
		t.Errorf("deploy steps while a landing ran = %d, in all %d; want 0 and 2", early, ship.deploys.Load())
	}
}

// Source: docs/howto/merge-pipeline.md, status reads running while a project lands and while a deploy waits or runs.
func TestDeployStatusReadsRunningForALandingOrADeploy(t *testing.T) {
	var g landingGate
	h, _ := g.TryShared()
	if !g.Busy() {
		t.Error("a landing does not read busy")
	}
	h.Release()
	done, err := g.Alone(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !g.Busy() {
		t.Error("a deploy does not read busy")
	}
	done()
	if g.Busy() {
		t.Error("a free gate reads busy")
	}
}

// Source: docs/howto/merge-pipeline.md, a wait lasts only as long as its request, and leaves the gate free.
func TestAWaitEndsWithItsRequest(t *testing.T) {
	var g landingGate
	short := func(wait func(context.Context) error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		got := make(chan error, 1)
		go func() { got <- wait(ctx) }()
		select {
		case err := <-got:
			if err == nil {
				t.Fatal("the wait must end with an error")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the wait outlived its request")
		}
	}
	landing, _ := g.TryShared()
	short(func(ctx context.Context) error { _, err := g.Alone(ctx, true); return err })
	landing.Release()
	if g.Busy() {
		t.Error("an abandoned deploy still reads busy")
	}
	done, err := g.Alone(context.Background(), true)
	if err != nil {
		t.Fatalf("the next deploy: %v", err)
	}
	short(func(ctx context.Context) error { _, err := g.Shared(ctx); return err })
	done()
	again, err := g.Alone(context.Background(), true)
	if err != nil {
		t.Fatalf("a deploy after an abandoned landing: %v", err)
	}
	again()
}

// Source: docs/howto/merge-pipeline.md, the supervisor loop starts no merge while a deploy runs.
func TestSupervisorLoopStartsNothingWhileADeployRuns(t *testing.T) {
	repo := newPostShipRepo(t)
	_, mgr := liveAPIServer(t, repo)
	_, sel := eligibleSelection(t, mgr, repo)
	done, err := daemonLandingGate.Alone(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	res, err := supervisorLoopMergeSelected(context.Background(), mgr, t.TempDir(),
		config.MergePipelineConfig{VersionFiles: isolateVersionFiles}, sel)
	if err != nil || res.Note != "a deploy is running, so no merge was started" || len(res.Merged) != 0 {
		t.Errorf("loop pass during a deploy = %+v, %v", res, err)
	}
}

// Source: design read 2, section 1 change 4: while a deploy holds the gate, no landing work starts, the one at daemon start included.
func TestStartReconcileWaitsForADeploy(t *testing.T) {
	mgr, err := autonomous.NewManager(t.TempDir(), autonomous.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	done, err := daemonLandingGate.Alone(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	passed := make(chan struct{})
	go func() {
		ReconcileMergePushesAtStart(context.Background(), mgr, &config.Config{DataDir: t.TempDir()})
		close(passed)
	}()
	select {
	case <-passed:
		t.Error("the start-up pass ran while a deploy held the gate")
	case <-time.After(300 * time.Millisecond):
	}
	done()
	select {
	case <-passed:
	case <-time.After(10 * time.Second):
		t.Fatal("the start-up pass never ran")
	}
}
