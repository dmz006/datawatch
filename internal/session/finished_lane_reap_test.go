package session

import (
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/workerprofile"
)

const laneTask = "Read /w/burst/LANE.md and follow it. ROLES: burst-owed, burst-l. LEASE: 10800. CARDS: 3."

const laneMarker = "● DATAWATCH_COMPLETE: 3 cards done: A, B, C"

const laneFooter = "  ⏵⏵ bypass permissions on (shift+tab to cycle)"

// lanePane is the screen of a lean lane: its echoed task, its last answer, the
// turn note, the input box and the footer.
func lanePane(answer, footer string) string {
	return "> " + laneTask + "\n\n● Read(LANE.md)\n  ⎿  Read 49 lines\n\n" + answer +
		"\n\n✻ Worked for 4m 2s\n\n────────────────────────────────────────\n❯ \n" +
		"────────────────────────────────────────\n" + footer + "\n"
}

// newLaneRig is a lean worker lane as the daemon records it, with the setting
// at 12 minutes.
func newLaneRig(t *testing.T, pane string) *idleRig {
	t.Helper()
	mgr, fake := newTestManagerWithFake(t)
	cfg := &config.Config{}
	cfg.Session.FinishedIdleCloseMinutes = 12
	mgr.SetConfig(cfg)
	r := &idleRig{t: t, mgr: mgr, fake: fake, now: time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)}
	mgr.clock = func() time.Time { return r.now }
	mgr.SetOnSessionLeaseRelease(func(s *Session) { r.released = append(r.released, s.FullID) })
	profile, ok := workerprofile.Builtin("minimal")
	if !ok {
		t.Fatal("no minimal worker profile")
	}
	delivered := r.now.Add(-time.Hour)
	r.sess = &Session{
		ID: "f002", FullID: "testhost-f002", Hostname: "testhost", TmuxSession: "cs-f002",
		BackendFamily: "claude-code", LLMRef: "claude-code", State: StateWaitingInput, Task: laneTask,
		WorkerProfile: &profile, DaemonDeliversTask: true, LaunchInputSent: true, InputCount: 2,
		TaskDeliveredAt: &delivered, CreatedAt: delivered, UpdatedAt: r.now,
	}
	if err := mgr.store.Save(r.sess); err != nil {
		t.Fatal(err)
	}
	fake.Pane["cs-f002"] = pane
	return r
}

func (r *idleRig) hooks(events ...string) {
	for _, e := range events {
		r.mgr.NoteHookBoardEvent(r.sess.FullID, e)
	}
}

// finishedTurn is what a lane's hooks send for a turn that ended normally.
var finishedTurn = []string{"UserPromptSubmit", "PostToolUse", "PostToolUse", "PostToolUse", "Stop"}

// Source: docs/howto/sessions-deep-dive.md "Ending finished idle sessions" (a finished interactive session is ended only when its own screen shows the completion line).
func TestFinishedLaneReap_ProseEndingIsLeft(t *testing.T) {
	for name, answer := range map[string]string{
		"queue empty": "● The queue is empty, stopping.",
		"lease out":   "● The lease has run out, so I stopped after 2 cards.",
		"question":    "● Should I push the branch as well?",
	} {
		t.Run(name, func(t *testing.T) {
			r := newLaneRig(t, lanePane(answer, laneFooter))
			r.hooks(finishedTurn...)
			r.wantLeft(r.run(3 * time.Hour))
		})
	}
}

// Source: docs/howto/sessions-deep-dive.md "Ending finished idle sessions" (a finished interactive session is ended only when its own screen shows the completion line).
func TestFinishedLaneReap_OwnCompletionLineIsEnded(t *testing.T) {
	r := newLaneRig(t, lanePane(laneMarker, laneFooter))
	r.hooks(finishedTurn...)
	r.wantLeft(r.run(11 * time.Minute))
	r.now = r.now.Add(time.Minute)
	ended := r.mgr.CloseFinishedIdle()
	if len(ended) != 1 || ended[0] != r.sess.FullID {
		t.Fatalf("ended = %v, want the lane after 12 minutes", ended)
	}
	got, _ := r.mgr.GetSession(r.sess.FullID)
	if got.State != StateComplete {
		t.Errorf("state = %s, want complete", got.State)
	}
	if len(r.released) != 1 {
		t.Errorf("capacity slot releases = %v, want exactly this lane", r.released)
	}
}

// Source: docs/howto/sessions-deep-dive.md "Ending finished idle sessions" (a finished interactive session is ended only when its own screen shows the completion line).
func TestFinishedLaneReap_APIErrorEndingIsLeft(t *testing.T) {
	for name, events := range map[string][]string{
		// A turn the API cut off sends no Stop.
		"no stop hook": {"UserPromptSubmit", "PostToolUse"},
		// The screen alone must still not prove it.
		"stop hook": finishedTurn,
	} {
		t.Run(name, func(t *testing.T) {
			r := newLaneRig(t, lanePane("  ⎿  API Error: Connection error.", laneFooter))
			r.hooks(events...)
			r.wantLeft(r.run(3 * time.Hour))
		})
	}
}

// Source: docs/howto/sessions-deep-dive.md "Ending finished idle sessions" (a finished interactive session is ended only when its own screen shows the completion line).
func TestFinishedLaneReap_CompletionLineWithSomethingOpenIsLeft(t *testing.T) {
	for name, pane := range map[string]string{
		"numbered choice": "DATAWATCH_COMPLETE: done\n────────────────\n ❯ 1. Yes\n   2. No\n",
		"running shell":   lanePane(laneMarker, "  ⏵⏵ bypass permissions on · 1 shell · ↓ to manage"),
	} {
		t.Run(name, func(t *testing.T) {
			r := newLaneRig(t, pane)
			r.hooks(finishedTurn...)
			r.wantLeft(r.run(3 * time.Hour))
		})
	}
}

// Source: docs/howto/sessions-deep-dive.md "Ending finished idle sessions" (a finished interactive session is ended only when its own screen shows the completion line).
func TestFinishedLaneReap_TurnOpenIsLeftUntilStop(t *testing.T) {
	r := newLaneRig(t, lanePane(laneMarker, laneFooter))
	r.hooks("UserPromptSubmit", "PostToolUse")
	r.wantLeft(r.run(time.Hour))
	r.hooks("Stop")
	r.now = r.now.Add(time.Minute)
	if ended := r.run(12 * time.Minute); len(ended) != 1 || ended[0] != r.sess.FullID {
		t.Errorf("ended = %v, want the lane once its turn stopped", ended)
	}
}
