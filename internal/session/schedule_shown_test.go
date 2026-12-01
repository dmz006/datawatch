package session

// A schedule that starts a session is finished with once the session exists.
// That is not the command succeeding, so no surface shows it as done: it reads
// started, with the session and that session's own result.

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShownSchedulesStartReadsStartedWithItsSessionsResult(t *testing.T) {
	sessions := map[string]Session{
		"h-ok":   {FullID: "h-ok", State: StateComplete},
		"h-bad":  {FullID: "h-bad", State: StateFailed},
		"h-run":  {FullID: "h-run", State: StateRunning},
		"h-held": {FullID: "h-held", State: StateWaitingInput, OneTimeShell: &OneTimeShell{Token: "t", Held: "someone has attached"}},
		"h-shut": {FullID: "h-shut", State: StateFailed, OneTimeShell: &OneTimeShell{Token: "t"}},
	}
	lookup := func(id string) (Session, bool) { s, ok := sessions[id]; return s, ok }
	spawn := func(id, sid string) *ScheduledCommand {
		return &ScheduledCommand{ID: id, Type: SchedTypeSpawn, State: SchedDone, ActiveSpawnID: sid, LastFireResult: "spawned"}
	}
	in := []*ScheduledCommand{
		spawn("a", "h-ok"), spawn("b", "h-bad"), spawn("c", "h-run"), spawn("d", "h-held"), spawn("e", "h-gone"), spawn("f", "h-shut"),
		{ID: "g", Type: SchedTypeNewSession, State: SchedDone, SessionID: "h-bad"},
		{ID: "h", Type: SchedTypeSpawn, State: SchedPending, CronExpr: "0 * * * *", ActiveSpawnID: "h-ok", LastFireResult: "spawned"},
		{ID: "i", Type: SchedTypeSpawn, State: SchedDone, FireHistory: []ScheduleFire{{Result: "spawned", SessionID: "h-ok"}}},
		{ID: "j", Type: SchedTypeSpawn, State: SchedFailed},
		{ID: "k", Type: SchedTypeCommand, State: SchedDone, SessionID: "h-ok"},
		{ID: "l", State: SchedPending, SessionID: "h-ok"},
	}
	want := map[string]struct{ state, sid, result, note string }{
		"a": {"started", "h-ok", "complete", ""},
		"b": {"started", "h-bad", "failed", ""},
		"c": {"started", "h-run", "running", ""},
		"d": {"started", "h-held", "waiting_input", "command not run: someone has attached"},
		"e": {"started", "h-gone", "unknown", "no record"},
		"f": {"started", "h-shut", "failed", "command not run"},
		"g": {"started", "h-bad", "failed", ""},
		"h": {"pending", "h-ok", "complete", ""},
		"i": {"started", "h-ok", "complete", ""},
		"j": {"failed", "", "", ""},
		"k": {"done", "", "", ""},
		"l": {"pending", "", "", ""},
	}
	got := ShownSchedules(in, lookup)
	if len(got) != len(in) {
		t.Fatalf("%d entries", len(got))
	}
	for _, sc := range got {
		w := want[sc.ID]
		if sc.State != w.state || sc.StartedSessionID != w.sid || sc.StartedSessionState != w.result {
			t.Errorf("%s: shown as state=%q session=%q result=%q, want %+v", sc.ID, sc.State, sc.StartedSessionID, sc.StartedSessionState, w)
		}
		if (w.note == "") != (sc.StartedSessionNote == "") || !strings.Contains(sc.StartedSessionNote, w.note) {
			t.Errorf("%s: note %q, want %q", sc.ID, sc.StartedSessionNote, w.note)
		}
		text := sc.RearmText()
		if w.sid != "" && (!strings.Contains(text, w.sid) || !strings.Contains(text, w.result) || !strings.Contains(text, w.note)) {
			t.Errorf("%s: chat and MCP line %q", sc.ID, text)
		}
		if w.state == "started" && (strings.HasPrefix(text, "done") || !strings.HasPrefix(text, "started")) {
			t.Errorf("%s: line %q", sc.ID, text)
		}
	}
	for _, sc := range in {
		if sc.State == SchedShownStarted || sc.StartedSessionID != "" {
			t.Fatalf("the stored entry %s was changed: %+v", sc.ID, sc)
		}
	}
}

// A task another terminal tool never took is not hidden behind its session's
// state, also after the held entry has ended.
func TestShownSchedulesNamesATaskThatWasNeverTyped(t *testing.T) {
	mgr, _ := newTestManagerWithFake(t)
	st, err := NewScheduleStore(filepath.Join(t.TempDir(), "s.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetScheduleStore(st)
	if err := mgr.SaveSession(&Session{ID: "aa01", FullID: "testhost-aa01", TmuxSession: "cs-aa01", State: StateComplete,
		Hostname: "testhost", BackendFamily: "gemini", OneShot: true, Task: "do it", UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	st.entries = append(st.entries, &ScheduledCommand{ID: "held1", SessionID: "testhost-aa01", Command: "do it", Kind: SchedKindHeldInput,
		HeldSource: heldTaskSource, State: SchedCancelled})
	st.mu.Unlock()
	got := mgr.ShownSchedules([]*ScheduledCommand{{ID: "a", Type: SchedTypeSpawn, State: SchedDone, ActiveSpawnID: "testhost-aa01"}})[0]
	if got.State != SchedShownStarted || got.StartedSessionState != "complete" || !strings.Contains(got.StartedSessionNote, "never typed") {
		t.Fatalf("shown as %q / %q / %q", got.State, got.StartedSessionState, got.StartedSessionNote)
	}
}
