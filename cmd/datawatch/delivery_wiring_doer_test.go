package main

import (
	"context"
	"strings"
	"testing"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/supervisorloop"
)

const doerTestSpec = "write an operator howto for the new billing page layout"

// Design piece 17: one doer request per finding key; at record only it is logged and nothing is created.
func TestDoerRequestsAreRecordedOnceAnEpisode(t *testing.T) {
	f := wireSourcesFixture(t, true)
	prd, err := f.amgr.CreatePRD(doerTestSpec, f.dir, "opencode", "", autonomouspkg.EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	doers := &shadowDoers{to: &shadowRequests{book: f.reqs, seen: map[string]bool{}},
		scope: doerScope(f.amgr, "host1"), holds: map[string]bool{}, episode: map[string]int{}}
	ctx := context.Background()
	wouldStart := func(key, subject string) bool {
		t.Helper()
		d, err := supervisorloop.RequestDoer(ctx, doers, nil,
			supervisorloop.DoerFinding{Kind: "stalled", Key: key, Subject: subject, Detail: "no progress"})
		if err != nil {
			t.Fatal(err)
		}
		return d.WouldStart
	}

	if !wouldStart("a", prd.ID) || wouldStart("a", prd.ID) {
		t.Fatalf("a finding that keeps reporting must be recorded once\nlog:\n%s", f.logs)
	}
	if !wouldStart("b", "node-1") {
		t.Fatalf("a second finding was not recorded\nlog:\n%s", f.logs)
	}
	if err := supervisorloop.ReleaseDoer(ctx, doers, "a"); err != nil {
		t.Fatal(err)
	}
	if !wouldStart("a", prd.ID) {
		t.Fatalf("a finding that resolved and came back was not recorded again\nlog:\n%s", f.logs)
	}

	log := f.logs.String()
	if got := strings.Count(log, "kind=ask role=supervisor scope=project:proj "); got != 2 {
		t.Errorf("%d request(s) in the Automaton's project scope, want 2\nlog:\n%s", got, log)
	}
	if got := strings.Count(log, "kind=ask role=supervisor scope=host:host1 "); got != 1 {
		t.Errorf("%d request(s) in this computer's scope, want 1\nlog:\n%s", got, log)
	}
	if n := len(f.reqs.Requests(delivery.RequestFilter{})); n != 0 {
		t.Errorf("shadow put %d request(s) into the store", n)
	}
}

// Design piece 17: the watch pass asks for a doer once the sources are started; with the delivery check off it does not.
// Takes one idle tick (a minute): no exported call runs a watch pass.
func TestDoerSourceIsWiredIntoTheSupervisorWatch(t *testing.T) {
	off := wireSourcesFixture(t, false)
	on := wireSourcesFixture(t, true) // the log goes to on.logs from here
	prd, err := on.amgr.CreatePRD(doerTestSpec, on.dir, "opencode", "", autonomouspkg.EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	watch := func(f *sourceFixture, found ...autonomouspkg.SupervisorWatchFinding) (*autonomouspkg.Coordinator, chan struct{}) {
		passed := make(chan struct{}, 1)
		f.amgr.SetSupervisorWatchFindingsFn(func(autonomouspkg.SupervisorWatchConfig, []*autonomouspkg.PRD) []autonomouspkg.SupervisorWatchFinding {
			select {
			case passed <- struct{}{}:
			default:
			}
			return found
		})
		c := autonomouspkg.NewCoordinator(f.amgr, duNoStarter{})
		c.Start()
		t.Cleanup(c.Stop)
		return c, passed
	}
	offWatch, offPassed := watch(off, autonomouspkg.SupervisorWatchFinding{
		Kind: autonomouspkg.SupervisorWatchTmuxRestart, Subject: "node-off", Text: "restarted"})
	onWatch, onPassed := watch(on,
		autonomouspkg.SupervisorWatchFinding{Kind: autonomouspkg.SupervisorWatchTmuxRestart, Subject: "node-on", Text: "restarted"},
		autonomouspkg.SupervisorWatchFinding{Kind: autonomouspkg.SupervisorWatchAutomatonNotMerged, Subject: prd.ID, Text: "not merged"})

	for _, passed := range []chan struct{}{offPassed, onPassed} {
		select {
		case <-passed:
		case <-time.After(3 * time.Minute):
			t.Fatal("no supervisor watch pass ran")
		}
	}
	// Stop waits for the tick under way, so the passes are over before the log is read.
	offWatch.Stop()
	onWatch.Stop()

	log := on.logs.String()
	for _, want := range []string{"would start a doer for finding \"tmux_restart\\x1fnode-on\"",
		"would start a doer for finding \"automaton_not_merged\\x1f" + prd.ID + "\"",
		"role=supervisor scope=host:host1 ", "role=supervisor scope=project:proj "} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q\nlog:\n%s", want, log)
		}
	}
	if strings.Contains(log, "node-off") {
		t.Errorf("with the delivery check off a doer request was recorded\nlog:\n%s", log)
	}
	if n := len(on.reqs.Requests(delivery.RequestFilter{})); n != 0 {
		t.Errorf("shadow put %d request(s) into the store", n)
	}
}
