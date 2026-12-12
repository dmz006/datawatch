// Source: docs/howto/merge-pipeline.md "Projects land independently"; design of the landing queue, "one lock per project".

package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/mergepipeline"
	"github.com/dmz006/datawatch/internal/workarea"
)

// gateShip is a ship runner whose pushes wait for the test: every push waits
// for holdAll, and the very first one also for holdFirst.
type gateShip struct {
	postShipSpyShip
	holdAll, holdFirst chan struct{}
	total              atomic.Int32
	pushing            atomic.Int32
	peak               atomic.Int32
	deploys            atomic.Int32
}

func (g *gateShip) Push(ctx context.Context, dir, b, tag string) error {
	n := g.pushing.Add(1)
	defer g.pushing.Add(-1)
	for {
		p := g.peak.Load()
		if n <= p || g.peak.CompareAndSwap(p, n) {
			break
		}
	}
	first := g.total.Add(1) == 1
	for _, ch := range []chan struct{}{g.holdAll, map[bool]chan struct{}{true: g.holdFirst}[first]} {
		if ch == nil {
			continue
		}
		select {
		case <-ch:
		case <-time.After(20 * time.Second):
		}
	}
	return nil
}

// Tag keeps two runs off the embedded spy's unlocked call list.
func (g *gateShip) Tag(context.Context, string, string, string) error { return nil }

func (g *gateShip) Deploy(context.Context, string) (mergepipeline.ShipResult, error) {
	g.deploys.Add(1)
	return mergepipeline.ShipResult{}, nil
}

// gateSpy is a run route double with two project folders and one lock store,
// as the daemon's Manager has.
type gateSpy struct {
	mergeRunSpy
	mu    sync.Mutex
	areas workarea.Areas
	locks *autonomous.MergeLocks
}

func (g *gateSpy) RecordMergeRun(r autonomous.MergePipelineRun) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mergeRunSpy.RecordMergeRun(r)
}
func (g *gateSpy) MergeLocks() (*autonomous.MergeLocks, error) { return g.locks, nil }
func (g *gateSpy) Areas() workarea.Areas                       { return g.areas }

// pushRecorded reports a recorded run whose push step finished ok.
func (g *gateSpy) pushRecorded() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, r := range g.runs {
		for _, st := range r.Steps {
			if st.Step == "push-release" && st.Result == autonomous.MergeStepOK {
				return true
			}
		}
	}
	return false
}

// twoProjectServer serves two projects, each a throwaway repository, and the
// project names: the daemon's own, and "second".
func twoProjectServer(t *testing.T, ship *gateShip) (s *Server, spy *gateSpy, own, second, ownDir, secondDir string) {
	t.Helper()
	ownDir, secondDir = newPostShipRepo(t), newPostShipRepo(t)
	locks, err := autonomous.NewMergeLocks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spy = &gateSpy{locks: locks, areas: workarea.NewLocal(workarea.Lookups{
		Project: func(name string) (workarea.ProjectRecord, bool) {
			return workarea.ProjectRecord{Dir: secondDir}, name == "second"
		},
		BaseRepo: func() string { return ownDir },
	})}
	spy.repo = ownDir
	cfg := &config.Config{Autonomous: config.AutonomousConfig{
		MergeDeployRunEnabled: true,
		MergePipeline:         config.MergePipelineConfig{VersionFiles: isolateVersionFiles},
	}}
	s = &Server{cfg: cfg, autonomousMgr: spy, mergeShip: ship, dataDir: t.TempDir()}
	return s, spy, filepath.Base(ownDir), "second", ownDir, secondDir
}

func newGateShip() *gateShip { return &gateShip{} }

func landOnce(s *Server, project string) *httptest.ResponseRecorder {
	return postMergeRun(s, http.MethodPost, `{"title":"Ship the feature","project":"`+project+`","branches":["feature"]}`)
}

func deployStatusRunning(s *Server) bool {
	rec := deployReq(s, s.handleAutonomousDeploy, http.MethodGet)
	return strings.Contains(rec.Body.String(), `"running":true`)
}

func TestTwoProjectsLandAtTheSameTime(t *testing.T) {
	ship := newGateShip()
	s, _, own, second, _, _ := twoProjectServer(t, ship)
	release := make(chan struct{})
	ship.holdAll = release
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	t.Cleanup(letGo)

	var wg sync.WaitGroup
	codes := map[string]*httptest.ResponseRecorder{}
	var mu sync.Mutex
	for _, p := range []string{own, second} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := landOnce(s, p)
			mu.Lock()
			codes[p] = rec
			mu.Unlock()
		}()
	}
	deadline := time.Now().Add(15 * time.Second)
	for ship.peak.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	overlapped := ship.peak.Load()
	letGo()
	wg.Wait()
	if overlapped < 2 {
		t.Fatalf("only %d landing was at its push at once; two projects must land at the same time", overlapped)
	}
	for p, rec := range codes {
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"result":"ok"`) {
			t.Errorf("project %s: %d %s", p, rec.Code, rec.Body)
		}
	}
}

func TestDeployWaitsForAnotherProjectsLanding(t *testing.T) {
	ship := newGateShip()
	s, spy, own, second, _, _ := twoProjectServer(t, ship)
	release := make(chan struct{})
	ship.holdFirst = release
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	t.Cleanup(letGo)

	landed := make(chan *httptest.ResponseRecorder, 1)
	go func() { landed <- landOnce(s, own) }()
	landingWaitFor(t, "the first landing at its push", func() bool { return ship.total.Load() == 1 })

	deployed := make(chan *httptest.ResponseRecorder, 1)
	go func() { deployed <- deployReq(s, s.handleAutonomousDeployRun, http.MethodPost) }()
	landingWaitFor(t, "the deploy to wait for the gate", func() bool { return daemonLandingGate.deploys.Load() == 1 })
	if !deployStatusRunning(s) {
		t.Error("the deploy status does not read running while a deploy waits")
	}

	again := make(chan *httptest.ResponseRecorder, 1)
	go func() { again <- landOnce(s, second) }()
	time.Sleep(300 * time.Millisecond)
	select {
	case rec := <-deployed:
		t.Fatalf("the deploy answered while a landing was between its push and its record: %d %s", rec.Code, rec.Body)
	case rec := <-again:
		t.Fatalf("a new run did not wait for the deploy: %d %s", rec.Code, rec.Body)
	default:
	}
	if n := ship.total.Load(); n != 1 {
		t.Fatalf("a new run reached its push while a deploy waited: %d", n)
	}

	letGo()
	rec := <-deployed
	if rec.Code != http.StatusOK {
		t.Fatalf("deploy = %d %s", rec.Code, rec.Body)
	}
	if !spy.pushRecorded() {
		t.Errorf("the deploy ended before the landing's push was recorded")
	}
	if rec := <-landed; rec.Code != http.StatusOK {
		t.Errorf("landing = %d %s", rec.Code, rec.Body)
	}
	if rec := <-again; rec.Code != http.StatusOK {
		t.Errorf("the run that waited = %d %s", rec.Code, rec.Body)
	}
	if ship.total.Load() != 2 {
		t.Errorf("the run that waited never pushed")
	}
}

func landingWaitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A second run for the same project is still refused with 409 and the saved
// lock's reason, while another project is not.
func TestSecondRunForTheSameProjectIsRefused(t *testing.T) {
	ship := newGateShip()
	s, _, own, _, _, _ := twoProjectServer(t, ship)
	release := make(chan struct{})
	ship.holdFirst = release
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	t.Cleanup(letGo)
	landed := make(chan *httptest.ResponseRecorder, 1)
	go func() { landed <- landOnce(s, own) }()
	landingWaitFor(t, "the first landing at its push", func() bool { return ship.total.Load() == 1 })

	rec := landOnce(s, own)
	letGo()
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "another merge holds this repository") {
		t.Errorf("second run for the same project = %d %s, want 409 with the lock's reason", rec.Code, rec.Body)
	}
	if first := <-landed; first.Code != http.StatusOK {
		t.Errorf("first landing = %d %s", first.Code, first.Body)
	}
}

// The deploy step of datawatch's own steps gives up the run's shared hold and
// waits for every other landing, so it never waits for itself.
func TestOwnDeployStepWaitsForOtherLandings(t *testing.T) {
	other, ok := daemonLandingGate.TryShared()
	if !ok {
		t.Fatal("the gate is not free")
	}
	mine, _ := daemonLandingGate.TryShared()
	r := &mergepipeline.Runner{}
	withDeployAfterLanding(mine)(r)

	got := make(chan func(), 1)
	go func() {
		done, err := r.BeforeDeploy(context.Background())
		if err != nil {
			t.Error(err)
			return
		}
		got <- done
	}()
	select {
	case <-got:
		t.Fatal("the deploy step started while another landing was running")
	case <-time.After(300 * time.Millisecond):
	}
	other.Release()
	var done func()
	select {
	case done = <-got:
	case <-time.After(10 * time.Second):
		t.Fatal("the deploy step never started after the other landing ended")
	}
	if _, ok := daemonLandingGate.TryShared(); ok {
		t.Error("a landing started while the deploy step held the gate alone")
	}
	done()
	mine.Release()
	h, ok := daemonLandingGate.TryShared()
	if !ok {
		t.Fatal("the gate is not free after the deploy step")
	}
	h.Release()
	if daemonLandingGate.Busy() {
		t.Error("the gate still reads busy")
	}
}

// gateProjectSpy answers the project each Automaton is linked to, as the daemon's Manager does.
type gateProjectSpy struct {
	*gateSpy
	projects map[string]string
}

func (g *gateProjectSpy) EffectiveProject(id string) (string, string) {
	return g.projects[id], "link"
}

// Source: docs/howto/merge-pipeline.md, "runs the merge of each Automaton in the folder of the project the Automaton names".
func TestRunWithoutAProjectLandsEachAutomatonInItsOwnProject(t *testing.T) {
	ship := newGateShip()
	s, spy, own, second, _, _ := twoProjectServer(t, ship)
	s.autonomousMgr = &gateProjectSpy{gateSpy: spy, projects: map[string]string{"a-own": own, "a-second": second}}
	release := make(chan struct{})
	ship.holdAll = release
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	t.Cleanup(letGo)

	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[string]*httptest.ResponseRecorder{}
	for _, id := range []string{"a-own", "a-second"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := postMergeRun(s, http.MethodPost, `{"title":"Ship the feature","automaton":"`+id+`","branches":["feature"]}`)
			mu.Lock()
			codes[id] = rec
			mu.Unlock()
		}()
	}
	deadline := time.Now().Add(15 * time.Second)
	for ship.peak.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	overlapped := ship.peak.Load()
	letGo()
	wg.Wait()
	if overlapped < 2 {
		t.Fatalf("only %d landing was at its push at once; two Automata of two projects must land at the same time", overlapped)
	}
	for id, rec := range codes {
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"result":"ok"`) {
			t.Errorf("Automaton %s: %d %s", id, rec.Code, rec.Body)
		}
	}
}
