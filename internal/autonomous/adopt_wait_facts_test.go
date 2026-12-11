package autonomous

import (
	"context"
	"errors"
	"testing"

	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/sessionfacts"
)

// factsFromFakes joins a test's state, completion and launch failure fakes into the one facts port.
func factsFromFakes(
	status func(string) (session.State, string, bool),
	completed func(string) bool,
	launchFailure func(string) error,
) func(string) (sessionfacts.Handle, sessionfacts.Facts, bool) {
	return func(id string) (sessionfacts.Handle, sessionfacts.Facts, bool) {
		var f sessionfacts.Facts
		state, family, ok := status(id)
		if !ok {
			return sessionfacts.Handle{}, f, false
		}
		f.State.Word = string(state)
		f.State.CompletionLine.Set = completed(id)
		if launchFailure != nil && (state == session.StateFailed || state == session.StateKilled) {
			f.State.Lost.Reason = launchFailure(id)
			f.State.Lost.Set = f.State.Lost.Reason != nil
		}
		return sessionfacts.Handle{ID: id, BackendFamily: family}, f, true
	}
}

// Design piece 66, second read change 7: the wait on an adopted worker decides "done" from the session facts.
func TestAdoptedWaitDecidesFromFacts(t *testing.T) {
	cutOff := &RestartCutOff{SessionID: "sess", Records: "made-up records"}
	for _, row := range []struct {
		name   string
		state  session.State
		line   bool
		lost   error
		gone   bool
		want   string
		nudges int
	}{
		{name: "complete", state: session.StateComplete},
		{name: "failed with a lost reason", state: session.StateFailed, line: true, lost: cutOff, want: cutOff.Error()},
		{name: "killed", state: session.StateKilled, want: "adopted session sess ended killed"},
		{name: "waiting with the completion line", state: session.StateWaitingInput, line: true},
		{name: "gone", gone: true, want: "adopted session sess no longer exists"},
		{name: "still running is nudged", state: session.StateRunning, nudges: 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newAdoptedFixture()
			line := row.line
			f.worker.onSend = func() { line = true }
			ports := f.ports()
			ports.Facts = func(id string) (sessionfacts.Handle, sessionfacts.Facts, bool) {
				var facts sessionfacts.Facts
				facts.State.Word = string(row.state)
				facts.State.CompletionLine.Set = line
				facts.State.Lost.Set, facts.State.Lost.Reason = row.lost != nil, row.lost
				return sessionfacts.Handle{ID: id, BackendFamily: WorkerNudgeFamily}, facts, !row.gone
			}

			err := WaitAdopted(context.Background(), AdoptedWait{PRDID: "prd", TaskID: "task", SessionID: "sess"}, ports)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != row.want {
				t.Fatalf("WaitAdopted = %q, want %q", got, row.want)
			}
			if row.lost != nil && !errors.Is(err, row.lost) {
				t.Errorf("the lost reason lost its type: %T", err)
			}
			if len(f.worker.sent) != row.nudges {
				t.Errorf("sent %d nudges, want %d", len(f.worker.sent), row.nudges)
			}
		})
	}

	// The daemon reads "alive" before the state word, so one read can hold an ended word without its lost reason.
	t.Run("ended while the facts were read", func(t *testing.T) {
		f := newAdoptedFixture()
		reads := 0
		ports := f.ports()
		ports.Facts = func(id string) (sessionfacts.Handle, sessionfacts.Facts, bool) {
			reads++
			var facts sessionfacts.Facts
			facts.State.Word = string(session.StateFailed)
			if reads == 1 {
				facts.Alive.Alive = true
			} else {
				facts.State.Lost.Set, facts.State.Lost.Reason = true, cutOff
			}
			return sessionfacts.Handle{ID: id, BackendFamily: WorkerNudgeFamily}, facts, true
		}

		err := WaitAdopted(context.Background(), AdoptedWait{PRDID: "prd", TaskID: "task", SessionID: "sess"}, ports)
		if !errors.Is(err, cutOff) {
			t.Fatalf("WaitAdopted = %v, want the lost reason from the next read", err)
		}
		if len(f.worker.sent) != 0 {
			t.Errorf("an ended worker was nudged: %q", f.worker.sent)
		}
	})
}
