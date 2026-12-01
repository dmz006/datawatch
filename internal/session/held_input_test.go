// What happens to a message that is not typed because the box is not free.

package session

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type hiRig struct {
	mgr    *Manager
	fake   *FakeTmux
	store  *ScheduleStore
	path   string
	sess   *Session
	alerts []ScheduleAlert
}

func hiNew(t *testing.T, backend, pane string) *hiRig {
	t.Helper()
	mgr, fake := newTestManagerWithFake(t)
	path := filepath.Join(t.TempDir(), "schedule.json")
	store, err := NewScheduleStore(path)
	if err != nil {
		t.Fatal(err)
	}
	r := &hiRig{mgr: mgr, fake: fake, store: store, path: path}
	mgr.SetScheduleStore(store)
	mgr.SetScheduleAlertHook(func(a ScheduleAlert) { r.alerts = append(r.alerts, a) })
	r.sess = uiSession(t, mgr, fake, "hi01", backend, uiPane(t, pane))
	return r
}

func (r *hiRig) show(t *testing.T, pane string) {
	t.Helper()
	tdrSetPane(r.fake, r.sess.TmuxSession, uiPane(t, pane))
}

func (r *hiRig) hold(text, source string) error {
	return r.mgr.HoldIfBusy(r.sess.FullID, text, source, func() error { return r.mgr.SendInput(r.sess.FullID, text, source) })
}

func (r *hiRig) holdTool(text, source string) error {
	return r.mgr.HoldToolIfBusy(r.sess.FullID, text, source, func() error { return r.mgr.SendToolInput(r.sess.FullID, text, source) })
}

// typed lists the texts typed into the session, in order.
func (r *hiRig) typed() []string {
	var out []string
	for _, c := range r.fake.CallsSnapshot() {
		if c.Session == r.sess.TmuxSession && strings.HasPrefix(c.Op, "send-keys") && len(c.Args) > 0 && c.Args[0] != "" {
			out = append(out, c.Args[0])
		}
	}
	return out
}

func (r *hiRig) pass(t *testing.T) { t.Helper(); r.mgr.processScheduledItems(t.Context()) }

func (r *hiRig) get(t *testing.T, id string) ScheduledCommand {
	t.Helper()
	sc, ok := r.store.Get(id)
	if !ok {
		t.Fatalf("schedule %s is gone", id)
	}
	return *sc
}

func TestHeld_AQueuedCommandWaitsShowsWhyAndIsTypedOnce(t *testing.T) {
	r := hiNew(t, "claude-code", "claude-nocolor-typed")
	sc, err := r.store.Add(r.sess.FullID, "wake up", time.Now().Add(-time.Minute), "")
	if err != nil {
		t.Fatal(err)
	}
	r.pass(t)
	r.pass(t)
	r.pass(t)
	if got := r.typed(); len(got) != 0 {
		t.Fatalf("typed %v over unsent text", got)
	}
	e := r.get(t, sc.ID)
	if e.State != SchedPending || e.RearmState != RearmStateWaitingInputBox || e.HeldSince == nil || !strings.Contains(e.LastError, "unsent text") {
		t.Errorf("not shown as waiting with the reason: %+v", e)
	}
	if len(r.alerts) != 1 || !r.alerts[0].InputBox {
		t.Errorf("%d alerts, want one for the wait: %+v", len(r.alerts), r.alerts)
	}
	r.show(t, "claude-nocolor-empty")
	r.pass(t)
	r.pass(t)
	if got := r.typed(); len(got) != 1 || got[0] != "wake up" {
		t.Fatalf("typed %v, want the command once", got)
	}
	if e = r.get(t, sc.ID); e.State != SchedDone || e.RearmState != "" || e.HeldSince != nil || e.LastError != "" {
		t.Errorf("the wait did not end: %+v", e)
	}
}

func TestHeld_ARecurringCommandIsTypedOnceNotOncePerMissedFire(t *testing.T) {
	r := hiNew(t, "pi", "pi-typed")
	sc, err := r.store.AddFull(AddOptions{SessionID: r.sess.FullID, Command: "tick", RunAt: time.Now().Add(-5 * time.Hour), RecurEvery: 3600})
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		r.pass(t)
	}
	if len(r.alerts) != 1 {
		t.Errorf("%d alerts, want the wait reported once", len(r.alerts))
	}
	r.show(t, "pi-empty")
	for range 5 {
		r.pass(t)
	}
	if got := r.typed(); len(got) != 1 {
		t.Fatalf("typed %v, want one delivery and no replay", got)
	}
	if e := r.get(t, sc.ID); e.State != SchedPending || !e.RunAt.After(time.Now()) || e.RearmState != "" {
		t.Errorf("not re-armed for its next fire: %+v", e)
	}
}

func TestHeld_AMessageSentOnceIsKeptOnceInOrderAndTheSenderIsTold(t *testing.T) {
	r := hiNew(t, "claude-code", "claude-nocolor-typed")
	err := r.hold("first", "exit-hook")
	var held *HeldInputError
	if !errors.As(err, &held) || !errors.Is(err, ErrInputHeld) || !strings.Contains(err.Error(), held.ScheduleID) {
		t.Fatalf("sender not told it is held: %v", err)
	}
	if !RefusedBeforeTyping(err) || TextMayBeInSession(err) {
		t.Errorf("a held message must read as nothing typed: %v", err)
	}
	var again *HeldInputError
	if err := r.hold("first", "exit-hook"); !errors.As(err, &again) || again.ScheduleID != held.ScheduleID {
		t.Errorf("the same text was held twice: %v", err)
	}
	// The box frees up, but a later message must not overtake the first.
	r.show(t, "claude-nocolor-empty")
	if err := r.holdTool("second", "mcp"); !errors.Is(err, ErrInputHeld) {
		t.Fatalf("second message overtook the held one: %v", err)
	}
	if n := len(r.store.List(SchedPending)); n != 2 {
		t.Fatalf("%d pending, want 2", n)
	}
	r.pass(t)
	r.pass(t)
	if got := r.typed(); len(got) != 2 || got[0] != "first" || got[1] != "second" {
		t.Fatalf("typed %v, want first then second", got)
	}
}

// A person's own send is never held, even while messages wait.
func TestHeld_APersonsSendPassesWaitingMessages(t *testing.T) {
	r := hiNew(t, "shell", "pi-empty")
	if err := r.hold("automated", "exit-hook"); !errors.Is(err, ErrInputHeld) {
		t.Fatalf("not held: %v", err)
	}
	if err := r.hold("mine", "cli"); err != nil {
		t.Fatalf("a person was held: %v", err)
	}
	if got := r.typed(); len(got) != 1 || got[0] != "mine" {
		t.Fatalf("typed %v", got)
	}
}

func TestHeld_SurvivesARestartAndEndsWithItsSession(t *testing.T) {
	r := hiNew(t, "shell", "pi-empty")
	var held *HeldInputError
	if err := r.hold("keep me", "exit-hook"); !errors.As(err, &held) {
		t.Fatalf("not held: %v", err)
	}
	again, err := NewScheduleStore(r.path)
	if err != nil {
		t.Fatal(err)
	}
	sc, ok := again.Get(held.ScheduleID)
	if !ok || sc.State != SchedPending || sc.Kind != SchedKindHeldInput || sc.HeldSource != "exit-hook" ||
		sc.HeldSince == nil || sc.RearmState != RearmStateWaitingInputBox || sc.Command != "keep me" {
		t.Fatalf("lost over a restart: %+v", sc)
	}
	r.store.CancelBySession(r.sess.FullID)
	if e := r.get(t, held.ScheduleID); e.State != SchedCancelled {
		t.Errorf("state %s after its session was killed", e.State)
	}
}

func TestHeld_AChainedCommandWaitsAndIsNotFailed(t *testing.T) {
	r := hiNew(t, "claude-code", "claude-nocolor-empty")
	first, err := r.store.Add(r.sess.FullID, "one", time.Now().Add(-time.Minute), "")
	if err != nil {
		t.Fatal(err)
	}
	next, err := r.store.Add(r.sess.FullID, "two", time.Time{}, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sent, err := r.mgr.FireScheduled(r.store, r.sess.FullID, first); !sent {
		t.Fatalf("first not sent: %v", err)
	}
	r.show(t, "claude-nocolor-typed")
	r.mgr.FireChained(r.store, r.sess.FullID, first.ID)
	if e := r.get(t, next.ID); e.State != SchedPending {
		t.Fatalf("chained command is %s, want pending", e.State)
	}
	r.show(t, "claude-nocolor-empty")
	r.pass(t)
	if got := r.typed(); len(got) != 2 || got[1] != "two" {
		t.Fatalf("typed %v", got)
	}
}

func TestHeld_TaskIsHeldThenTypedOnceAndMarkedDelivered(t *testing.T) {
	r := hiNew(t, "claude-code", "claude-nocolor-typed")
	r.sess.OneShot = true
	if err := r.mgr.SaveSession(r.sess); err != nil {
		t.Fatal(err)
	}
	tdrInstallFakeClock(t, r.mgr, time.Now())
	if !r.mgr.ClaimTaskDelivery(r.sess.FullID) {
		t.Fatal("claim lost")
	}
	if err := r.mgr.DeliverOneShotTask(r.sess.FullID, tdTask, 2, 3*time.Second, time.Second); !errors.Is(err, ErrInputHeld) {
		t.Fatalf("task not held: %v", err)
	}
	if !r.store.taskIsHeld(r.sess.FullID) || r.mgr.ClaimTaskDelivery(r.sess.FullID) {
		t.Error("want the task held and the delivery claim kept")
	}
	r.show(t, "claude-nocolor-empty")
	r.pass(t)
	r.pass(t)
	if got := r.typed(); len(got) != 1 || got[0] != tdTask {
		t.Fatalf("typed %v, want the task once", got)
	}
	if !r.mgr.TaskDelivered(r.sess.FullID) {
		t.Error("task not marked delivered: an idle nudge would send it again")
	}
}

// hiRacer is a terminal where, as soon as datawatch has typed, the box shows
// `after`: someone else was typing at the same moment.
type hiRacer struct {
	*FakeTmux
	after string
}

func (h hiRacer) SendKeysGuarded(session, keys string, _ time.Duration, veto func(string) bool) error {
	if err := h.record("send-keys-settle", session, keys); err != nil {
		return err
	}
	tdrSetPane(h.FakeTmux, session, h.after)
	return submitUnlessVetoed(h, session, keys, veto)
}

// Someone starts typing between the look and the Enter: no Enter, and the
// text is not typed a second time.
func TestHeld_TextAppearingWhileTypingIsNeverSubmitted(t *testing.T) {
	r := hiNew(t, "claude-code", "claude-nocolor-empty")
	r.mgr.tmux = hiRacer{r.fake, strings.Replace(uiPane(t, "claude-nocolor-typed"), "hello unsent words", "half a sentwake up", 1)}
	sc, err := r.store.Add(r.sess.FullID, "wake up", time.Now().Add(-time.Minute), "")
	if err != nil {
		t.Fatal(err)
	}
	sent, serr := r.mgr.FireScheduled(r.store, r.sess.FullID, sc)
	if sent || !errors.Is(serr, ErrTypedBesideText) || !TextMayBeInSession(serr) {
		t.Fatalf("sent=%v err=%v", sent, serr)
	}
	for _, c := range r.fake.CallsSnapshot() {
		if c.Op == "enter" {
			t.Fatalf("Enter was pressed over someone's text: %+v", r.fake.CallsSnapshot())
		}
	}
	if e := r.get(t, sc.ID); e.State != SchedFailed {
		t.Errorf("state %s: a one-time command whose text is in the box must not be typed again", e.State)
	}
}

func TestTextBesideOurs(t *testing.T) {
	box := func(s string) string {
		return strings.Replace(uiPane(t, "claude-nocolor-typed"), "hello unsent words", s, 1)
	}
	for name, tc := range map[string]struct {
		pane, sent string
		want       bool
	}{
		"only ours":                 {box("run the tests"), "run the tests", false},
		"ours, part shown":          {box("the tests"), "run the tests", false},
		"theirs before ours":        {box("pleaserun the tests"), "run the tests", true},
		"theirs after ours":         {box("run the tests and"), "run the tests", true},
		"a paste chip alone":        {box("[Pasted text #1 +9 lines]"), "a\nb", false},
		"a chip and their words":    {box("[Pasted text #1 +9 lines] mine"), "a\nb", true},
		"not yet drawn":             {uiPane(t, "claude-nocolor-queued-placeholder"), "run the tests", false},
		"slash command with a hint": {uiPane(t, "claude-nocolor-slash-hint"), "/add-dir", false},
		"no box":                    {"nothing here", "run the tests", false},
	} {
		if got := textBesideOurs("claude-code", tc.pane, tc.sent); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// The traps of telling a suggestion from typed text.
func TestCheckInputBox_Traps(t *testing.T) {
	const rule = "────────────\n"
	claude := func(row string) string { return rule + "❯ " + row + "\n" + rule + "  ⏵⏵ auto mode on\n" }
	for name, tc := range map[string]struct {
		pane string
		free bool
	}{
		"fresh-session example, no dimming":     {claude("\x1b[7mT\x1b[0mry \"write a test for <filepath>\""), true},
		"fresh-session example, dimmed":         {claude("\x1b[7mT\x1b[0;2mry \"anything\"\x1b[0m"), true},
		"unfocused dim suggestion":              {claude("\x1b[2mrun the tests\x1b[0m"), true},
		"other grey suggestion with no dimming": {claude("\x1b[7mr\x1b[0mun the tests"), false},
		"typed words starting like the example": {claude("\x1b[7mT\x1b[0mry harder"), false},
		"the example typed, cursor at the end":  {claude("Try \"fix lint errors\"\x1b[7m \x1b[0m"), false},
		"one typed character under the cursor":  {claude("\x1b[7my\x1b[0m"), false},
		"truecolour text is not dim":            {claude("\x1b[38;2;2;2;2mtyped\x1b[39m"), false},
		"256 colour 2 is not dim":               {claude("\x1b[38;5;2mtyped\x1b[39m"), false},
		"typed text then a dim completion":      {claude("/he\x1b[7ml\x1b[0;2mp\x1b[0m"), false},
		"second row typed":                      {rule + "❯ \n  more\x1b[7m \x1b[0m\n" + rule, false},
		"a prompt glyph with no box around it":  {"❯ \n", false},
		"a dialog choice":                       {claude("1. Yes"), false},
		"an old box far above other output":     {claude("") + strings.Repeat("$ ls\n", 20), false},
		"a shell prompt using the same glyph":   {"~/work\n❯ \x1b[7m \x1b[0m\n", false},
	} {
		if got := checkInputBox("claude-code", tc.pane) == nil; got != tc.free {
			t.Errorf("%s: free=%v, want %v", name, got, tc.free)
		}
	}
}
