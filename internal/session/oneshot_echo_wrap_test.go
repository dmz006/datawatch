package session

import (
	"strings"
	"testing"
)

// Regression: the pi one-shot launch line echoes "...echo 'DATAWATCH_COMPLETE: pi session ended'; else ..."
// When an 80-column pane wraps that echo so a row starts with the marker, the
// one-shot finish check counted the echoed command as the worker's completion
// and the reaper ended the session while pi was still running.
const wrappedPiEchoPane = `$ cd '/srv/wrk/pxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx' && pi --approve
 --model 'prov/model-a'  "$(cat '/tmp/dw-test-tmp-1371006046/datawatch-pi-task-c
s-abc-3778337191.txt')"; pi_status=$?; rm -f '/tmp/dw-test-tmp-1371006046/datawa
tch-pi-task-cs-abc-3778337191.txt'; echo; if [ "$pi_status" -eq 0 ]; then echo '
DATAWATCH_''COMPLETE: pi session ended'; else echo "DATAWATCH_""PI_FAILED: pi exited
 with status $pi_status"; fi; exit "$pi_status"
`

func TestOneShotFinish_WrappedEchoedLaunchLineIsNotCompletion(t *testing.T) {
	if !strings.Contains(wrappedPiEchoPane, "\nDATAWATCH_''COMPLETE: pi session ended") {
		t.Fatal("fixture must wrap the marker to the start of a row")
	}
	m := newTestManager(t)
	fake := NewFakeTmux()
	m.tmux = fake
	sess := &Session{ID: "x", FullID: "full-x", OneShot: true, TmuxSession: "cs-abc", State: StateRunning}
	if err := m.store.Save(sess); err != nil {
		t.Fatal(err)
	}
	fake.Pane["cs-abc"] = wrappedPiEchoPane
	if reason := m.oneShotFinishReason(sess); reason != "" {
		t.Fatalf("echoed launch command counted as completion: %q", reason)
	}
}

func TestOneShotFinish_PrintedCompletionStillCounts(t *testing.T) {
	m := newTestManager(t)
	fake := NewFakeTmux()
	m.tmux = fake
	sess := &Session{ID: "y", FullID: "full-y", OneShot: true, TmuxSession: "cs-def", State: StateRunning}
	if err := m.store.Save(sess); err != nil {
		t.Fatal(err)
	}
	fake.Pane["cs-def"] = "$ pi --approve\n  output\nDATAWATCH_COMPLETE: pi session ended\n$ "
	if reason := m.oneShotFinishReason(sess); reason == "" {
		t.Fatal("a printed completion line must still finish the one-shot")
	}
}
