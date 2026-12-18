package autonomous

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/supervisorloop"
)

func requireCodeNotice(t *testing.T, n alerts.Notice, code string, level alerts.Level, args []string, title, body string) {
	t.Helper()
	if n.Code() != code || n.Level() != level || !reflect.DeepEqual(n.Args(), args) {
		t.Fatalf("notice = code %q level %q args %q, want %q %q %q", n.Code(), n.Level(), n.Args(), code, level, args)
	}
	if gt, gb := n.Text(); gt != title || gb != body {
		t.Fatalf("Text() = %q, %q, want %q, %q", gt, gb, title, body)
	}
}

func (r *oneShotRig) firstAlert(t *testing.T) string {
	t.Helper()
	waitFor(t, "the delivery alert", func() bool { return len(r.view().alerts) > 0 })
	return r.view().alerts[0]
}

func onlyNoticeWithCode(t *testing.T, c *noticeCatcher, code string) alerts.Notice {
	t.Helper()
	var hits []alerts.Notice
	for _, n := range c.take() {
		if n.Code() == code {
			hits = append(hits, n)
		}
	}
	if len(hits) != 1 {
		t.Fatalf("notices with code %q = %d, want 1", code, len(hits))
	}
	return hits[0]
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAutomationAlertSitesRaiseTheirCodes(t *testing.T) {
	t.Run("budget paused", func(t *testing.T) {
		h := newCoordHarness(t, 0)
		c := &noticeCatcher{}
		h.c.alertFn = c.sink
		at := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
		a := &Automation{ID: "au1", Name: "Nightly", BudgetState: &BudgetState{ResumeAt: &at}}
		h.c.afterBudget(a, &budgetEffect{action: BudgetActionPaused, reason: "day ceiling reached", changed: true})
		requireCodeNotice(t, onlyNoticeWithCode(t, c, "automation_budget_paused"), "automation_budget_paused", alerts.LevelWarn,
			[]string{"Nightly", "au1", "day ceiling reached", "2026-12-17T10:00:00Z"},
			"Automation paused: budget reached", `Automation "Nightly" (au1) is paused: day ceiling reached. It resumes by itself at 2026-12-17T10:00:00Z.`)
	})
	t.Run("budget resumed by itself", func(t *testing.T) {
		m, c := levelFixture(t)
		m.budgetResumed(nil, &Automation{ID: "au1", Name: "Nightly"}, &BudgetState{Action: "paused", Window: "day"}, budgetActor)
		requireCodeNotice(t, onlyNoticeWithCode(t, c, "automation_budget_resumed"), "automation_budget_resumed", alerts.LevelInfo,
			[]string{"Nightly", "au1", "day"},
			"Automation resumed: budget available", `Automation "Nightly" (au1) resumed by itself: the budget window reset and the day ceiling no longer stops it.`)
	})
	t.Run("blocked", func(t *testing.T) {
		h := newCoordHarness(t, 0)
		c := &noticeCatcher{}
		h.c.alertFn = c.sink
		h.c.blocked(&Automation{ID: "au1", Name: "Nightly"}, "member m2 failed", nil)
		requireCodeNotice(t, onlyNoticeWithCode(t, c, "automation_blocked"), "automation_blocked", alerts.LevelWarn,
			[]string{"Nightly", "au1", "member m2 failed"}, "Automation blocked", `Automation "Nightly" (au1): member m2 failed`)
	})
	t.Run("blocked with the failed task", func(t *testing.T) {
		h := newTriageHarness(t, 1, 10)
		c := &noticeCatcher{}
		h.h.c.alertFn = c.sink
		a := h.h.force(h.h.makeAuto(nil, 1))
		h.failPRD(t, 0, "boom", "operator ended it")
		h.h.c.SetReady()
		h.h.event(0, PRDFailed)
		n := onlyNoticeWithCode(t, c, "automation_blocked_task")
		args := n.Args()
		if n.Level() != alerts.LevelWarn || len(args) != 4 || args[0] != a.Name || args[1] != a.ID || !strings.Contains(args[3], "Task error: boom") {
			t.Fatalf("notice = level %q args %q", n.Level(), args)
		}
		if _, body := n.Text(); !strings.HasSuffix(body, "\n\n"+args[3]) {
			t.Fatalf("body %q does not end with the task details %q", body, args[3])
		}
	})
	t.Run("idle", func(t *testing.T) {
		h, now := idleHarness(t, 10)
		c := &noticeCatcher{}
		h.c.alertFn = c.sink
		a := h.force(h.makeAuto(nil, 1))
		since := *now
		setIdle(t, h, a, AutomationActive, &since)
		*now = since.Add(11 * time.Minute)
		h.c.checkIdle()
		requireCodeNotice(t, onlyNoticeWithCode(t, c, "automation_idle"), "automation_idle", alerts.LevelWarn,
			[]string{a.Name, a.ID, "11"}, "Automation "+a.Name+" idle",
			"Automation "+a.Name+" ("+a.ID+") has been idle for 11 minutes with no member running.")
	})
	t.Run("completed", func(t *testing.T) {
		h := newCoordHarness(t, 2)
		c := &noticeCatcher{}
		h.c.alertFn = c.sink
		a := h.force(h.makeAuto([][3]string{{"m1", "", ""}}, 2))
		h.setStatus(0, PRDCompleted)
		h.event(0, PRDCompleted)
		h.setStatus(1, PRDCompleted)
		h.event(1, PRDCompleted)
		member := h.prds[1].Title
		if member == "" {
			member = h.prds[1].ID
		}
		n := onlyNoticeWithCode(t, c, "automation_completed")
		requireCodeNotice(t, n, "automation_completed", alerts.LevelInfo, []string{a.Name, member},
			"Automation completed", `Automation "`+a.Name+`" completed: `+member+` finished with no on_complete edge`)
	})
	t.Run("completed names the member the step finished", func(t *testing.T) {
		st := &stepper{a: &Automation{Name: "Nightly"}, eff: &stepEffects{details: map[string]any{}}, now: time.Now()}
		st.complete("Build")
		if st.eff.completedMember != "Build" || !st.eff.completed {
			t.Fatalf("effects = completed %v member %q, want true Build", st.eff.completed, st.eff.completedMember)
		}
		if want := `Automation "Nightly" completed: Build finished with no on_complete edge`; st.advNote != want {
			t.Fatalf("advance note = %q, want %q", st.advNote, want)
		}
	})
	t.Run("waiting for you", func(t *testing.T) {
		h := newCoordHarness(t, 0)
		c := &noticeCatcher{}
		h.c.alertFn = c.sink
		a := &Automation{ID: "au1", Name: "Nightly"}
		h.c.decisionWaitAlert(a, &AutomationMember{ID: "m1", Question: "Pick a colour?"}, Question{ID: "q-9"})
		n := onlyNoticeWithCode(t, c, "automation_waiting_for_you")
		requireCodeNotice(t, n, "automation_waiting_for_you", alerts.LevelWarn,
			[]string{"Nightly", "au1", "m1", "q-9", "Pick a colour?"}, "Automation waiting for you",
			"Automation \"Nightly\" (au1): member m1 is waiting for your answer to question q-9: Pick a colour?\nOnly this branch waits; the Automation is not blocked and its other branches keep running.")
		if n.Args()[3] != "q-9" || !alerts.CodeAutomationWaitingForYou.IsPrompt() {
			t.Fatalf("the web app reads the question id from args[3] and the prompt flag: %q", n.Args())
		}
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestCleanupDiskAlertCodeFollowsWhatCrossed(t *testing.T) {
	pct := func(n int) *int { return &n }
	wt := &CleanupDiskCheck{Path: "/w", Percent: pct(91), Alert: true, Threshold: 85}
	tmp := &CleanupDiskCheck{Path: "/t", Percent: pct(96), Alert: true, Threshold: 90}
	folder := TempFolderInfo{Path: "/t/a", Size: 1 << 30, Liveness: true}
	cases := []struct {
		name string
		st   CleanupStatus
		code string
		args []string
	}{
		{"nothing named", CleanupStatus{WorktreeDisk: &CleanupDiskCheck{Path: "/w", Percent: pct(10)}}, "automaton_cleanup_disk_unnamed", []string{}},
		{"worktree disk", CleanupStatus{WorktreeDisk: wt}, "automaton_cleanup_disk_full",
			[]string{"the disk holding the Automaton worktree base /w is at 91% (threshold 85%)"}},
		{"both disks", CleanupStatus{WorktreeDisk: wt, TempDisk: tmp}, "automaton_cleanup_disk_full",
			[]string{"the disk holding the Automaton worktree base /w is at 91% (threshold 85%); and the disk holding the daemon's temp folder /t is at 96% (threshold 90%)"}},
		{"temp disk with folders", CleanupStatus{TempDisk: tmp, BiggestTempFolders: []TempFolderInfo{folder}}, "automaton_cleanup_disk_full_folders",
			[]string{"the disk holding the daemon's temp folder /t is at 96% (threshold 90%)", " /t/a — about 1.0 GiB — no running process holds it;"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := cleanupDiskNotice(tc.st)
			if n.Code() != tc.code || n.Level() != alerts.LevelWarn || !reflect.DeepEqual(n.Args(), tc.args) {
				t.Fatalf("notice = code %q level %q args %q, want %q %q", n.Code(), n.Level(), n.Args(), tc.code, tc.args)
			}
			if title, _ := n.Text(); title != "Disk almost full (Automaton cleanup)" {
				t.Fatalf("title = %q", title)
			}
		})
	}
	m, c := levelFixture(t)
	m.alertCleanupDisk(CleanupStatus{TempDisk: tmp})
	if n := onlyNoticeWithCode(t, c, "automaton_cleanup_disk_full"); n.Level() != alerts.LevelWarn {
		t.Fatalf("level = %q", n.Level())
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestLifecycleAlertSitesRaiseTheirCodes(t *testing.T) {
	t.Run("webhook drop", func(t *testing.T) {
		c := &noticeCatcher{}
		s := &WebhookSink{cfg: WebhookSinkConfig{RaiseAlert: func(n alerts.Notice) { c.sink(n) }, Now: time.Now}}
		_ = s.drop(&webhookRun{subID: "sub1", host: "hooks.example.net"}, 4, 500, "failed", "status 500")
		requireCodeNotice(t, onlyNoticeWithCode(t, c, "lifecycle_webhook_failed"), "lifecycle_webhook_failed", alerts.LevelError,
			[]string{"sub1", "hooks.example.net", "4", "status 500"}, "Lifecycle webhook delivery failed",
			"Subscription sub1: delivery to hooks.example.net was dropped after 4 attempt(s): status 500")
	})
	t.Run("peer forward drop", func(t *testing.T) {
		c := &noticeCatcher{}
		f := &PeerForwarder{cfg: PeerForwarderConfig{RaiseAlert: func(n alerts.Notice) { c.sink(n) }}}
		_ = f.drop(&forwardRun{subID: "sub1", peer: "peer-a"}, 3, "failed", "connection refused")
		requireCodeNotice(t, onlyNoticeWithCode(t, c, "lifecycle_peer_forward_failed"), "lifecycle_peer_forward_failed", alerts.LevelError,
			[]string{"sub1", "peer-a", "3", "connection refused"}, "Lifecycle peer forward failed",
			"Subscription sub1: forwarding to peer peer-a was dropped after 3 attempt(s): connection refused")
	})
	t.Run("peer event reads", func(t *testing.T) {
		c := &noticeCatcher{}
		s := &PeerEventSubscriber{cfg: PeerEventSubscriberConfig{RaiseAlert: func(n alerts.Notice) { c.sink(n) }}}
		s.alert(alerts.CodeLifecyclePeerEventUnauthorized, "peer-a", "status 401")
		s.alert(alerts.CodeLifecyclePeerEventRetrying, "peer-a", "5", "timeout")
		got := c.take()
		if len(got) != 2 || got[0].Code() != "lifecycle_peer_event_unauthorized" || got[1].Code() != "lifecycle_peer_event_retrying" || got[1].Level() != alerts.LevelError {
			t.Fatalf("notices = %v", got)
		}
	})
	t.Run("supervisor wake waits", func(t *testing.T) {
		c := &noticeCatcher{}
		set := &SupervisorWakeSet{memory: supervisorloop.NewWakeSendMemory(), closed: true}
		set.cfg.Alert = func(n alerts.Notice) { c.sink(n) }
		events := []supervisorloop.WakeEvent{{Kind: "task_held", AutomatonID: "a1"}}
		set.wait(events, alerts.CodeSupervisorWakeWaitingSessionFinished, "claude-1")
		n := onlyNoticeWithCode(t, c, "supervisor_wake_waiting_session_finished")
		if want := []string{"claude-1", "1", events[0].Line()}; n.Level() != alerts.LevelWarn || !reflect.DeepEqual(n.Args(), want) {
			t.Fatalf("level %q args %q, want %q", n.Level(), n.Args(), want)
		}
		if _, body := n.Text(); !strings.HasPrefix(body, "session claude-1 has said it is finished. Nothing was typed; 1 wake(s) wait.") {
			t.Fatalf("body = %q", body)
		}
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestOneTimeDeliveryAlertsKeepTheirEnglish(t *testing.T) {
	t.Run("message could not be saved", func(t *testing.T) {
		r := newOneShotRig(t)
		sub := r.add(t)
		dir := filepath.Dir(r.store.path)
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		r.fire()
		waitFor(t, "the save-failure warning", func() bool { return len(r.view().alerts) == 1 })
		a := r.firstAlert(t)
		if !strings.HasPrefix(a, "warn|Subscription delivery not typed yet|subscription="+sub.ID+" session=") ||
			!strings.HasSuffix(a, ". The message could not be saved, so nothing was typed. datawatch holds it in memory and tries again; a daemon restart before a save works would lose it.") {
			t.Fatalf("alert = %q", a)
		}
	})
	t.Run("nothing was typed", func(t *testing.T) {
		r := newOneShotRig(t, errRefusedBeforeTyping, errRefusedBeforeTyping, errRefusedBeforeTyping)
		sub := r.add(t)
		r.fire()
		r.waitState(t, sub.ID, "not_typed")
		a := r.firstAlert(t)
		if !strings.HasPrefix(a, "warn|Subscription delivery not typed yet|subscription="+sub.ID+" session=") ||
			!strings.HasSuffix(a, " reason=prompt_on_screen. Nothing was typed. datawatch keeps the message and tries again until it can type it into this session. Delete the subscription to cancel it.") {
			t.Fatalf("alert = %q", a)
		}
	})
	t.Run("review needed", func(t *testing.T) {
		r := newOneShotRig(t, errPromptAfterTyping)
		sub := r.add(t)
		r.fire()
		r.waitState(t, sub.ID, "review_needed")
		a := r.firstAlert(t)
		if !strings.HasPrefix(a, "error|Subscription delivery: review needed|review needed: subscription="+sub.ID+" session=") ||
			!strings.Contains(a, " reason=") ||
			!strings.HasSuffix(a, ". datawatch cannot tell that the session got this one-time message and does not send it again. Check the session; delete the subscription when done.") {
			t.Fatalf("alert = %q", a)
		}
	})
	t.Run("send outcome unknown", func(t *testing.T) {
		r := newSentRig(t)
		sub := r.add(t, SubscriptionSink{Type: SinkWebhook, Target: r.recv.srv.URL + "/hook", SecretRef: webhookTestRef})
		r.recv.block.Store(true)
		r.m.emit(startedEvent())
		select {
		case <-r.recv.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("the receiver was never called")
		}
		r.restart(t)
		waitFor(t, "the subscription paused", func() bool {
			s, _, ok := r.sendState(t, sub.ID)
			return ok && s == "paused"
		})
		want := "error|Subscription paused: send outcome unknown|subscription=" + sub.ID + " sink=webhook reason=interrupted. datawatch stopped while it was making this one-time call and cannot tell that it arrived, so it does not make it again. Check the receiver; delete the subscription when done."
		if a := r.alertsText(); a != want {
			t.Fatalf("alert = %q, want %q", a, want)
		}
	})
	t.Run("unsure send into a session", func(t *testing.T) {
		rec := &sessionPushRecorder{inputErr: errPromptAfterTyping}
		m, store, _ := newEngineForTest(t, rec, sessionTable{"ops": 0}, 0)
		c := &noticeCatcher{}
		m.SetAlertSink(c.sink)
		sub, err := store.Add(Subscription{
			Filter: LifecycleFilter{Kinds: []string{KindTaskSessionStarted}},
			Sink:   SubscriptionSink{Type: SinkSession, Target: "ops"},
		})
		if err != nil {
			t.Fatal(err)
		}
		m.emit(startedEvent())
		waitFor(t, "the review alert", func() bool { return len(c.take()) == 1 })
		if lv := c.take()[0].Level(); lv != alerts.LevelError {
			t.Fatalf("level = %q, want error", lv)
		}
		title, body := c.take()[0].Text()
		wantBody := "review needed: subscription=" + sub.ID + " session=ops. The send failed after keys were sent, so datawatch does not send it again. Check the session."
		if title != "Subscription delivery: review needed" || body != wantBody {
			t.Fatalf("alert = %q, %q", title, body)
		}
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestSupervisorWakeAlertsKeepTheirEnglish(t *testing.T) {
	const tail = " wake(s) wait. datawatch keeps trying, into the designated supervisor session only, while the wake is on. Waiting wakes are saved and kept across a daemon restart (a save that fails is logged), the oldest are dropped beyond 200, and nothing is tried while the wake is turned off. First: "
	cases := []struct {
		name   string
		target string
		err    error
		head   string
	}{
		{"no session", "", nil, "no supervisor session can take input now. Nothing was typed; 1"},
		{"prompt on screen", "sup", errRefusedBeforeTyping, "session sup shows a prompt or its screen cannot be read. Nothing was typed; 1"},
		{"session finishing", "sup", session.ErrSessionFinishing, "session sup has said it is finished. Nothing was typed; 1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var errs []error
			if tc.err != nil {
				errs = append(errs, tc.err)
			}
			r := newWakeDeliveryRig(tc.target, errs...)
			set := r.register(t, nil)
			r.failed(set, "t1")
			_, _, got, _ := r.state()
			if len(got) != 1 || !strings.HasPrefix(got[0], "warn|Supervisor wake not delivered yet|"+tc.head+tail) ||
				!strings.HasSuffix(got[0], ". See datawatch supervisor-loop wake.") || !strings.Contains(got[0], "task=t1") {
				t.Fatalf("alerts = %q", got)
			}
		})
	}
	t.Run("send failed in an unknown way", func(t *testing.T) {
		r := newWakeDeliveryRig("sup", errPromptAfterTyping)
		set := r.register(t, nil)
		r.failed(set, "t1")
		_, _, got, _ := r.state()
		if len(got) != 1 || !strings.HasPrefix(got[0], "error|Supervisor wake: review needed|review needed: session=sup: ") ||
			!strings.Contains(got[0], "task=t1") ||
			!strings.HasSuffix(got[0], ". datawatch cannot tell that the session got this wake and will not type it again.") {
			t.Fatalf("alerts = %q", got)
		}
	})
	t.Run("saving the work under way failed", func(t *testing.T) {
		c := &noticeCatcher{}
		set := &SupervisorWakeSet{memory: supervisorloop.NewWakeSendMemory(), closed: true}
		set.cfg.Alert = func(n alerts.Notice) { c.sink(n) }
		set.wait([]supervisorloop.WakeEvent{{Kind: "task_held", AutomatonID: "a1"}}, alerts.CodeSupervisorWakeWaitingCannotSave)
		if _, body := onlyNoticeWithCode(t, c, "supervisor_wake_waiting_cannot_save").Text(); !strings.HasPrefix(body, "datawatch cannot save its work under way. Nothing was typed; 1"+tail) {
			t.Fatalf("body = %q", body)
		}
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestPeerEventAlertsKeepTheirEnglish(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		ps := newPeerSubServer(t, func(_ int, _ *http.Request, w http.ResponseWriter) {
			http.Error(w, "no", status)
		})
		rec := &peerSubRecorder{}
		sub := peerSubSubscriber(rec, peerSubPeer(ps.URL), peerSubSettings())
		if err := sub.Start(context.Background(), PeerEventSource{Peer: "peer-alpha", Queue: "q"}); err != nil {
			t.Fatal(err)
		}
		peerSubWaitFor(t, "the goroutine to stop", func() bool { return len(sub.Running()) == 0 })
		sub.StopAll()
		_, _, alertsGot, _ := rec.snapshot()
		if len(alertsGot) != 1 || !strings.HasPrefix(alertsGot[0], "Lifecycle peer subscription failed: Peer peer-alpha no longer accepts this daemon's token or grant; the subscription stopped: ") {
			t.Fatalf("status %d: alerts = %q", status, alertsGot)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestPeerEventRetryAlertNamesThePeerAndTheCount(t *testing.T) {
	ps := newPeerSubServer(t, func(n int, _ *http.Request, w http.ResponseWriter) {
		switch {
		case n <= 4:
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		case n == 5:
			peerSubPage(w, []LifecycleEvent{peerSubEvent("ev-late", "daemon-alpha")}, 9)
		default:
			peerSubPage(w, nil, 9)
		}
	})
	rec := &peerSubRecorder{}
	settings := peerSubSettings()
	sub := peerSubSubscriber(rec, peerSubPeer(ps.URL), settings)
	defer sub.StopAll()
	if err := sub.Start(context.Background(), PeerEventSource{Peer: "peer-alpha", Queue: "q"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	peerSubWaitFor(t, "recovery", func() bool { evs, _, _, _ := rec.snapshot(); return len(evs) == 1 })
	_, _, got, _ := rec.snapshot()
	want := "Lifecycle peer subscription failed: Reading events from peer peer-alpha failed " + strconv.Itoa(settings.MaxAttempts) + " times in a row; it keeps retrying: "
	if len(got) != 1 || !strings.HasPrefix(got[0], want) {
		t.Fatalf("alerts = %q, want one starting %q", got, want)
	}
}

func (r *wakeDeliveryRig) registerRaising(t *testing.T, c *noticeCatcher, journal *supervisorloop.Journal) *SupervisorWakeSet {
	t.Helper()
	st := supervisorloop.DefaultWakeSettings()
	st.Enabled, st.Kinds, st.CoalesceSeconds = true, []string{"task.failed"}, 0
	set := RegisterSupervisorWake(SupervisorWakeConfig{
		Subscriber: r, Settings: st, Clock: r.clock, Record: r.record, Journal: journal, Alert: func(n alerts.Notice) { c.sink(n) },
		Run:     func(supervisorloop.WakeBatch) {},
		Session: func() string { return r.target },
		SendInput: func(id, text string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			if len(r.errs) > 0 {
				err := r.errs[0]
				r.errs = r.errs[1:]
				if err != nil {
					return err
				}
			}
			return nil
		},
	})
	if set == nil {
		t.Fatal("set not registered")
	}
	t.Cleanup(set.Close)
	return set
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestSupervisorWakeAlertsRaiseTheirCodes(t *testing.T) {
	cases := []struct {
		name   string
		target string
		err    error
		code   string
		level  alerts.Level
		args   int
	}{
		{"no session", "", nil, "supervisor_wake_waiting_no_session", alerts.LevelWarn, 2},
		{"prompt on screen", "sup", errRefusedBeforeTyping, "supervisor_wake_waiting_session_prompt", alerts.LevelWarn, 3},
		{"session finishing", "sup", session.ErrSessionFinishing, "supervisor_wake_waiting_session_finished", alerts.LevelWarn, 3},
		{"send failed in an unknown way", "sup", errPromptAfterTyping, "supervisor_wake_review_needed", alerts.LevelError, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var errs []error
			if tc.err != nil {
				errs = append(errs, tc.err)
			}
			r := newWakeDeliveryRig(tc.target, errs...)
			c := &noticeCatcher{}
			set := r.registerRaising(t, c, nil)
			r.failed(set, "t1")
			n := onlyNoticeWithCode(t, c, tc.code)
			if n.Level() != tc.level || len(n.Args()) != tc.args {
				t.Fatalf("notice = level %q args %q, want %q and %d args", n.Level(), n.Args(), tc.level, tc.args)
			}
			if tc.target != "" && n.Args()[0] != tc.target {
				t.Fatalf("args[0] = %q, want the session %q", n.Args()[0], tc.target)
			}
		})
	}
	t.Run("the wake run cannot be saved", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "journal.json")
		journal, err := supervisorloop.OpenJournal(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
		r := newWakeDeliveryRig("sup")
		c := &noticeCatcher{}
		set := r.registerRaising(t, c, journal)
		set.sendRun([]supervisorloop.WakeEvent{{Kind: "task_held", AutomatonID: "a1"}}, "run-1")
		n := onlyNoticeWithCode(t, c, "supervisor_wake_waiting_cannot_save")
		if n.Level() != alerts.LevelWarn || len(n.Args()) != 2 || n.Args()[0] != "1" {
			t.Fatalf("notice = level %q args %q", n.Level(), n.Args())
		}
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestBudgetCleanupAndPeerAlertsRaiseTheirCodesOnTheRealPaths(t *testing.T) {
	t.Run("budget resumed through the coordinator", func(t *testing.T) {
		h := newCoordHarness(t, 0)
		c := &noticeCatcher{}
		h.c.alertFn = c.sink
		h.m.budgetResumed(h.c, &Automation{ID: "au1", Name: "Nightly"}, &BudgetState{Action: "paused", Window: "day"}, budgetActor)
		n := onlyNoticeWithCode(t, c, "automation_budget_resumed")
		if n.Level() != alerts.LevelInfo || !reflect.DeepEqual(n.Args(), []string{"Nightly", "au1", "day"}) {
			t.Fatalf("notice = level %q args %q", n.Level(), n.Args())
		}
	})
	t.Run("disk alert from the triage poll", func(t *testing.T) {
		h := newCoordHarness(t, 0)
		c := &noticeCatcher{}
		h.c.alertFn = c.sink
		h.m.cleanupStatus.stat = fixedStatser{Blocks: 100000, Bavail: 15000}
		h.c.triagePass()
		n := onlyNoticeWithCode(t, c, "automaton_cleanup_disk_full")
		if n.Level() != alerts.LevelWarn || len(n.Args()) != 1 {
			t.Fatalf("notice = level %q args %q", n.Level(), n.Args())
		}
	})
	t.Run("disk alert body for the cleanup text", func(t *testing.T) {
		pct := 91
		st := CleanupStatus{WorktreeDisk: &CleanupDiskCheck{Path: "/w", Percent: &pct, Alert: true, Threshold: 85}}
		_, want := cleanupDiskNotice(st).Text()
		if got := cleanupDiskAlertBody(st); got != want || !strings.HasPrefix(got, "Automaton cleanup: the disk holding the Automaton worktree base /w is at 91% (threshold 85%)") {
			t.Fatalf("body = %q", got)
		}
	})
	t.Run("peer subscription refused", func(t *testing.T) {
		ps := newPeerSubServer(t, func(_ int, _ *http.Request, w http.ResponseWriter) { http.Error(w, "no", http.StatusOK) })
		rec := &peerSubRecorder{}
		got := &noticeCatcher{}
		sub := NewPeerEventSubscriber(PeerEventSubscriberConfig{
			LookupPeer: func(name string) (PeerRef, bool) { return peerSubPeer(ps.URL), name == "peer-alpha" },
			LocalHost:  func() string { return peerSubLocal },
			Settings:   func() ForwardSettings { return peerSubSettings() },
			NewClient:  func(_ bool, _ string, timeout time.Duration) *http.Client { return &http.Client{Timeout: timeout} },
			Publish:    rec.publish, Audit: rec.audit,
			RaiseAlert:   func(n alerts.Notice) { got.sink(n) },
			PollInterval: time.Millisecond, Sleep: rec.sleep, Jitter: func() float64 { return 0.5 },
		})
		if err := sub.Start(context.Background(), PeerEventSource{Peer: "peer-alpha"}); err == nil {
			t.Fatal("Start accepted a source with no queue")
		}
		n := onlyNoticeWithCode(t, got, "lifecycle_peer_event_refused")
		if n.Level() != alerts.LevelError || len(n.Args()) != 2 || n.Args()[0] != "peer-alpha" || !strings.Contains(n.Args()[1], "the queue name is required") {
			t.Fatalf("notice = level %q args %q", n.Level(), n.Args())
		}
	})
}
