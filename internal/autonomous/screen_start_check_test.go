package autonomous

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

// Design piece 66: an adopted worker's start is judged from its screen, which is read only while it waits.
func TestScreenStartCheckReadsThePaneOnlyWhileWaiting(t *testing.T) {
	var read []string
	base := time.Date(2026, 10, 25, 8, 0, 0, 0, time.UTC)
	check := NewScreenStartCheck("sess-wait", func(id string) (string, error) {
		read = append(read, id)
		return adoptedTestPaneSilent, nil
	}, adoptedTestLimit, base, time.Time{})

	for _, state := range []string{"running", ""} {
		obs, judged := check.Observe(base.Add(2*time.Minute), state)
		if stalled, _ := obs.Stalled(); stalled || !judged {
			t.Fatalf("state %q: stalled=%v judged=%v", state, stalled, judged)
		}
	}
	if len(read) != 0 {
		t.Fatalf("the screen was read outside waiting_input: %v", read)
	}
	check.Observe(base.Add(3*time.Minute), sessionStateWaitingInput)
	if !reflect.DeepEqual(read, []string{"sess-wait"}) {
		t.Fatalf("screen reads = %v, want one read of sess-wait", read)
	}
}

// docs/howto/autonomous-recovery.md, "Only silence longer than the bound ends a session":
// a tick that saw nothing is not silence.
func TestScreenStartCheckEmptyOrFailedReadJudgesNothing(t *testing.T) {
	base := time.Date(2026, 10, 25, 8, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		pane string
		err  error
	}{
		{name: "empty pane"},
		{name: "read error", pane: adoptedTestPaneSilent, err: errors.New("capture failed")},
	} {
		check := NewScreenStartCheck("sess-blank", func(string) (string, error) { return tc.pane, tc.err },
			adoptedTestLimit, base, time.Time{})
		obs, judged := check.Observe(base.Add(2*time.Minute), sessionStateWaitingInput)
		if stalled, _ := obs.Stalled(); stalled || judged || check.FailureTail() != nil {
			t.Fatalf("%s: stalled=%v judged=%v tail=%v", tc.name, stalled, judged, check.FailureTail())
		}
	}
}

// Design piece 66 and the same how-to step: the start bound runs from the last evidence of life,
// else from the launch time, and keeps the screen's last lines when it fires.
func TestScreenStartCheckTrackerJudgesTheScreen(t *testing.T) {
	base := time.Date(2026, 10, 25, 8, 0, 0, 0, time.UTC)
	pane := func(string) (string, error) { return adoptedTestPaneSilent, nil }
	for _, tc := range []struct {
		name     string
		lastLife time.Time
		after    time.Duration
		stalled  bool
	}{
		{name: "inside the limit from launch", after: 30 * time.Second},
		{name: "past the limit from launch", after: 2 * time.Minute, stalled: true},
		{name: "inside the limit from the last sign of life", lastLife: base.Add(5 * time.Minute), after: 5*time.Minute + 30*time.Second},
		{name: "past the limit from the last sign of life", lastLife: base.Add(5 * time.Minute), after: 7 * time.Minute, stalled: true},
	} {
		check := NewScreenStartCheck("sess-judge", pane, adoptedTestLimit, base, tc.lastLife)
		obs, judged := check.Observe(base.Add(tc.after), sessionStateWaitingInput)
		stalled, _ := obs.Stalled()
		if stalled != tc.stalled || !judged {
			t.Fatalf("%s: stalled=%v judged=%v", tc.name, stalled, judged)
		}
		var want []string
		if tc.stalled {
			want = LastLines(adoptedTestPaneSilent, startFailureTailLines)
		}
		if tail := check.FailureTail(); !reflect.DeepEqual(tail, want) {
			t.Fatalf("%s: failure lines = %v, want %v", tc.name, tail, want)
		}
	}
}
