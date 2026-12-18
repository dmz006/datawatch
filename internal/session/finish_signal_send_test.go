// A one-shot worker that has signalled it is finished takes no more messages:
// every send is refused with the reason, nothing is typed, and the session
// record says what was not delivered.

package session

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
)

// paneSends counts the calls that put text or keys into a pane.
func paneSends(fake *FakeTmux, tmuxSession string) int {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	n := 0
	for _, c := range fake.Calls {
		if c.Session == tmuxSession && strings.HasPrefix(c.Op, "send") {
			n++
		}
	}
	return n
}

func timelineOf(t *testing.T, mgr *Manager, sess *Session) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(mgr.dataDir, "sessions", sess.FullID, "timeline.md"))
	if err != nil {
		t.Fatalf("timeline: %v", err)
	}
	return string(b)
}

func TestSendsToASignalledWorkerAreRefusedAndNamed(t *testing.T) {
	sends := map[string]func(*Manager, string) error{
		"api":      func(m *Manager, id string) error { return m.SendInput(id, "MSG-api more work", "api") },
		"schedule": func(m *Manager, id string) error { return m.SendInput(id, "MSG-schedule more work", "schedule") },
		"mcp-tool": func(m *Manager, id string) error { return m.SendToolInput(id, "MSG-mcp-tool more work", "mcp") },
		"raw-keys": func(m *Manager, id string) error { return m.SendRawKeys(id, "MSG-raw-keys") },
		"automated-keys": func(m *Manager, id string) error {
			return m.SendAutomatedRawKeys(id, "MSG-automated-keys", "auto")
		},
		"request-text":   func(m *Manager, id string) error { return m.SendRequestText(id, "R1", "MSG-request-text") },
		"request-notice": func(m *Manager, id string) error { return m.SendRequestNotice(id, "MSG-request-notice") },
	}
	for name, send := range sends {
		t.Run(name, func(t *testing.T) {
			mgr, fake, sess, _ := startSignalSession(t, "pi", "do it", &StartOptions{OneShot: true})
			var told []string
			mgr.SetNotDeliveredHook(func(sessionID string, n alertspkg.Notice) {
				title, body := n.Text()
				if n.Code() != "session_message_not_delivered" || n.Level() != alertspkg.LevelWarn {
					t.Errorf("notice = code %q level %q, want session_message_not_delivered warn", n.Code(), n.Level())
				}
				told = append(told, sessionID+" | "+title+" | "+body)
			})
			writeSignal(t, mgr, sess, "done", time.Second)
			before := paneSends(fake, sess.TmuxSession)
			err := send(mgr, sess.FullID)
			if !errors.Is(err, ErrSessionFinishing) {
				t.Fatalf("send = %v, want ErrSessionFinishing", err)
			}
			if TextMayBeInSession(err) {
				t.Errorf("a caller cannot tell from %q that nothing was typed", err)
			}
			if got := paneSends(fake, sess.TmuxSession) - before; got != 0 {
				t.Errorf("%d sends reached the pane, want 0", got)
			}
			want := "MSG-" + name
			if name == "request-text" {
				want = "request R1 typed"
			}
			line := timelineOf(t, mgr, sess)
			if !strings.Contains(line, "input-not-delivered") {
				t.Errorf("the timeline does not say a message was not delivered:\n%s", line)
			}
			if name != "request-text" && !strings.Contains(line, want) {
				t.Errorf("the timeline does not name %q:\n%s", want, line)
			}
			if name == "request-text" && strings.Contains(line+strings.Join(told, " "), "MSG-request-text") {
				t.Errorf("a request's words were kept:\n%s\n%v", line, told)
			}
			if len(told) != 1 || !strings.HasPrefix(told[0], sess.FullID+" | ") {
				t.Fatalf("alerts = %v, want one for %s", told, sess.FullID)
			}
			if name != "request-text" && !strings.Contains(told[0], want) {
				t.Errorf("the alert does not name %q: %s", want, told[0])
			}
		})
	}
}

// The same message tried again and again is named once; another one is named too.
func TestARepeatedRefusedMessageAlertsOnce(t *testing.T) {
	mgr, _, sess, _ := startSignalSession(t, "pi", "do it", &StartOptions{OneShot: true})
	n := 0
	mgr.SetNotDeliveredHook(func(string, alertspkg.Notice) { n++ })
	writeSignal(t, mgr, sess, "done", time.Second)
	for i := 0; i < 3; i++ {
		_ = mgr.SendInput(sess.FullID, "again", "api")
	}
	_ = mgr.SendInput(sess.FullID, "another", "api")
	if n != 2 {
		t.Fatalf("alerts = %d, want 2", n)
	}
}

func TestSendsStayOpenWithoutASignalAndToInteractiveSessions(t *testing.T) {
	mgr, _, sess, _ := startSignalSession(t, "pi", "do it", &StartOptions{OneShot: true})
	if err := mgr.SendInput(sess.FullID, "before the signal", "api"); err != nil {
		t.Fatalf("no signal: %v", err)
	}
	other, _, interactive, _ := startSignalSession(t, "pi", "do it", &StartOptions{})
	path := other.FinishSignalPath(interactive)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeSignal(t, other, interactive, "done", time.Second)
	if err := other.SendInput(interactive.FullID, "carry on", "api"); err != nil {
		t.Fatalf("interactive session: %v", err)
	}
	if err := other.SendRawKeys(interactive.FullID, "x"); err != nil {
		t.Fatalf("interactive session, raw keys: %v", err)
	}
}

// A new daemon over the same data refuses too, and a schedule that fires into
// the worker is marked failed with the reason.
func TestScheduleToASignalledWorkerFailsWithTheReasonAfterARestart(t *testing.T) {
	mgr, _, sess, _ := startSignalSession(t, "pi", "do it", &StartOptions{OneShot: true})
	writeSignal(t, mgr, sess, "done", time.Second)
	if err := mgr.store.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := NewManager("testhost", mgr.dataDir, "/bin/echo", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.Close() })
	next.WithFakeTmux()
	store, err := NewScheduleStore(filepath.Join(t.TempDir(), "schedules.json"))
	if err != nil {
		t.Fatal(err)
	}
	sc, err := store.AddFull(AddOptions{SessionID: sess.FullID, Command: "MSG-sched", RunAt: time.Now().Add(-time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := next.FireScheduled(store, sess.FullID, sc)
	if sent || !errors.Is(err, ErrSessionFinishing) {
		t.Fatalf("FireScheduled = %v, %v; want a refusal", sent, err)
	}
	for _, got := range store.List() {
		if got.ID != sc.ID {
			continue
		}
		if got.State != SchedFailed || !strings.Contains(got.LastError, "said it is finished") {
			t.Fatalf("schedule state=%s error=%q, want failed with the reason", got.State, got.LastError)
		}
		return
	}
	t.Fatal("the schedule is gone")
}

// A daemon that restarts with an unproven task delivery must not end a
// signalled worker as one that never got its task.
func TestTaskDeliveryLeavesASignalledWorkerAlone(t *testing.T) {
	mgr, fake, sess, _ := startSignalSession(t, "pi", "do it", &StartOptions{OneShot: true, PRDID: "prd1", TaskID: "t1"})
	writeSignal(t, mgr, sess, "done", time.Second)
	before := paneSends(fake, sess.TmuxSession)
	if err := mgr.DeliverOneShotTask(sess.FullID, "do it", 2, 10*time.Millisecond, time.Millisecond); err != nil {
		t.Fatalf("DeliverOneShotTask = %v, want nil: the worker signalled, so it has its task", err)
	}
	if got := stateOf(t, mgr, sess); got != StateRunning {
		t.Fatalf("state = %s, want running until the signal ends it", got)
	}
	if got := paneSends(fake, sess.TmuxSession) - before; got != 0 {
		t.Errorf("%d sends reached the pane, want 0", got)
	}
}

// The resume datawatch itself schedules must not leave a signalled worker rate
// limited for ever: nothing is typed, and the signal can end it.
func TestRateLimitResumeOfASignalledWorkerTypesNothingAndLetsItEnd(t *testing.T) {
	mgr, fake, sess, _ := startSignalSession(t, "pi", "do it", &StartOptions{OneShot: true, PRDID: "prd1", TaskID: "t1"})
	writeSignal(t, mgr, sess, "done", finishSignalGrace+time.Second)
	if err := mgr.SetState(sess.FullID, StateRateLimited); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SendInput(sess.FullID, "MSG-while-limited", "api"); !errors.Is(err, ErrSessionFinishing) {
		t.Fatalf("send while rate limited = %v, want a refusal", err)
	}
	store, err := NewScheduleStore(filepath.Join(t.TempDir(), "schedules.json"))
	if err != nil {
		t.Fatal(err)
	}
	sc, err := store.AddFull(AddOptions{SessionID: sess.FullID, Command: rateLimitResumeMsg, RunAt: time.Now().Add(-time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	before := paneSends(fake, sess.TmuxSession)
	_, _ = mgr.FireScheduled(store, sess.FullID, sc)
	if got := paneSends(fake, sess.TmuxSession) - before; got != 0 {
		t.Errorf("%d sends reached the pane, want 0", got)
	}
	mgr.ApplyFinishSignals()
	if got := stateOf(t, mgr, sess); got != StateComplete {
		t.Fatalf("state = %s, want complete", got)
	}
}

// A schedule made after the signal could never be typed: it is refused when it
// is made, and what it would have sent is named too.
func TestScheduleMadeForASignalledWorkerIsRefusedAndNamed(t *testing.T) {
	mgr, _, sess, _ := startSignalSession(t, "pi", "do it", &StartOptions{OneShot: true})
	store, err := NewScheduleStore(filepath.Join(t.TempDir(), "schedules.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetScheduleStore(store)
	mgr.EnableScheduleTargetCheck()
	n := 0
	mgr.SetNotDeliveredHook(func(string, alertspkg.Notice) { n++ })
	writeSignal(t, mgr, sess, "done", time.Second)
	_, err = store.AddFull(AddOptions{SessionID: sess.FullID, Command: "MSG-new-schedule", RunAt: time.Now().Add(time.Hour)})
	if !errors.Is(err, ErrScheduleRefused) || !errors.Is(err, ErrSessionFinishing) {
		t.Fatalf("AddFull = %v, want a refusal with the reason", err)
	}
	if n != 1 || !strings.Contains(timelineOf(t, mgr, sess), "MSG-new-schedule") {
		t.Errorf("alerts = %d; timeline:\n%s", n, timelineOf(t, mgr, sess))
	}
}
