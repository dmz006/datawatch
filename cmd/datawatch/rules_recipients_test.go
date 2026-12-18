package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/session"
)

type fakeRulesSource struct{ text string }

func (f *fakeRulesSource) DefaultPack() (string, error)                  { return f.text, nil }
func (f *fakeRulesSource) ProjectPack(string) (string, bool, error)      { return "", false, nil }
func (f *fakeRulesSource) ProjectRulesFile(string) (string, bool, error) { return "", false, nil }

type fakeRulesRequests struct{ views []delivery.RequestView }

func (f *fakeRulesRequests) Create(_ context.Context, _ delivery.Caller, in delivery.CreateInput) (delivery.RequestView, bool, error) {
	v := delivery.RequestView{Request: delivery.Request{
		Kind: in.Kind, Role: in.Role, Scope: in.Scope, Source: in.Source, Created: time.Now(),
	}}
	f.views = append(f.views, v)
	return v, true, nil
}

func (f *fakeRulesRequests) List(context.Context, delivery.Caller, delivery.RequestFilter) ([]delivery.RequestView, error) {
	return append([]delivery.RequestView(nil), f.views...), nil
}

func rulesTestSessions() []*session.Session {
	started := time.Now().Add(-time.Hour)
	return []*session.Session{
		{FullID: "h-aa01", LaunchRole: "supervisor", State: session.StateRunning, CreatedAt: started},
		{FullID: "h-bb02", LaunchRole: "builder", State: session.StateRunning, CreatedAt: started},
		{FullID: "h-cc03", State: session.StateRunning, CreatedAt: started},
		{FullID: "h-dd04", LaunchRole: "supervisor", State: session.StateComplete, CreatedAt: started},
	}
}

// Design piece 9: rules by role reach every session in full.
func TestRulesRecipientsListRunningSessionsWithARole(t *testing.T) {
	r := rulesRecipients{
		list: rulesTestSessions, requests: &fakeRulesRequests{}, src: &fakeRulesSource{text: "rule one"}, cfg: &config.Config{},
	}
	got, err := r.Recipients(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].SessionID != "h-aa01" {
		t.Fatalf("recipients = %+v, want the supervisor session only: a builder has no rules", got)
	}
	if got[0].Role != "supervisor" || got[0].Given != "" || len(got[0].Uncovered) != 0 {
		t.Errorf("supervisor recipient = %+v", got[0])
	}
}

// Operator decision A (05-F028): the text of every applicable rule reaches the
// session. A role with no rule has nothing applicable, so it gets no request.
func TestRulesPassAsksNothingForARoleWithoutRules(t *testing.T) {
	var sessions []*session.Session
	reqs := &fakeRulesRequests{}
	now := time.Now()
	pass := delivery.RulesPass{
		Start: rulesStartFile{dir: t.TempDir()},
		Recipients: rulesRecipients{list: func() []*session.Session { return sessions },
			requests: reqs, src: &fakeRulesSource{text: "rule one"}, cfg: &config.Config{}},
		Requests: reqs, Alarm: &rulesAlarm{}, Now: func() time.Time { return now },
	}
	ctx := context.Background()
	if _, err := delivery.RunRulesPass(ctx, pass); err != nil {
		t.Fatal(err)
	}
	// Started after the start mark, so a session that has rules is asked at once.
	start := func(id, role string) {
		sessions = append(sessions, &session.Session{FullID: id, LaunchRole: role,
			State: session.StateRunning, CreatedAt: now.Add(time.Second)})
	}
	for _, role := range []string{"worker", "verifier", "planner", "judge"} {
		start("h-"+role, role)
	}
	if res, err := delivery.RunRulesPass(ctx, pass); err != nil || res.Created != 0 || len(reqs.views) != 0 {
		t.Fatalf("pass with roles without rules = %+v, %v, requests %+v; want none", res, err, reqs.views)
	}
	start("h-sup", "supervisor")
	if res, err := delivery.RunRulesPass(ctx, pass); err != nil || res.Created != 1 || reqs.views[0].Scope.ID != "h-sup" {
		t.Fatalf("pass with a new supervisor = %+v, %v; want its one request", res, err)
	}
}

// Design piece 9: rules by role reach every session in full.
func TestRulesPassCreatesOneRequestWhenTheRulesChange(t *testing.T) {
	src := &fakeRulesSource{text: "rule one"}
	reqs := &fakeRulesRequests{}
	now := time.Now()
	pass := delivery.RulesPass{
		Start:      rulesStartFile{dir: t.TempDir()},
		Recipients: rulesRecipients{list: rulesTestSessions, requests: reqs, src: src, cfg: &config.Config{}},
		Requests:   reqs,
		Alarm:      &rulesAlarm{},
		Now:        func() time.Time { return now },
	}
	ctx := context.Background()
	if res, err := delivery.RunRulesPass(ctx, pass); err != nil || res.Created != 0 {
		t.Fatalf("first pass = %+v, %v; want no request, only the start mark", res, err)
	}
	src.text = "rule one, changed"
	res, err := delivery.RunRulesPass(ctx, pass)
	if err != nil || res.Created != 1 {
		t.Fatalf("second pass = %+v, %v; want exactly one request", res, err)
	}
	if len(reqs.views) != 1 || reqs.views[0].Scope.ID != "h-aa01" {
		t.Fatalf("requests = %+v, want one for the supervisor session", reqs.views)
	}
	if res, err := delivery.RunRulesPass(ctx, pass); err != nil || res.Created != 0 {
		t.Fatalf("third pass = %+v, %v; want none, the change was already asked", res, err)
	}
}

// Design piece 9: rules by role reach every session in full.
func TestRulesVersionOfAScopeIsEmptyWhenUnknown(t *testing.T) {
	byID := map[string]*session.Session{}
	for _, s := range rulesTestSessions() {
		byID[s.FullID] = s
	}
	get := func(id string) (*session.Session, bool) { s, ok := byID[id]; return s, ok }
	version := rulesVersionOf(get, &fakeRulesSource{text: "rule one"}, &config.Config{})
	for _, sc := range []delivery.Scope{
		{Kind: delivery.ScopeProject, ID: "h-aa01"},
		{Kind: delivery.ScopeSession, ID: "h-nope"},
		{Kind: delivery.ScopeSession, ID: "h-cc03"},
	} {
		if v := version(sc); v != "" {
			t.Errorf("version(%+v) = %q, want empty", sc, v)
		}
	}
	if v := version(delivery.Scope{Kind: delivery.ScopeSession, ID: "h-aa01"}); v == "" {
		t.Error("a session with a launch role has a version")
	}
}

// docs/howto/requests.md, rules requests: the alarm stays open, also over a restart, until it is acknowledged.
func TestRulesAlarmClosesWhenAcknowledged(t *testing.T) {
	dir := t.TempDir()
	engine := func() *delivery.Engine {
		t.Helper()
		e, err := delivery.New(delivery.Options{Dir: dir})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	e := engine()
	alerts := 0
	a := &rulesAlarm{list: e, alert: func(alertspkg.Notice) { alerts++ }}
	const key = "alarm:requests_rules_over_limit:raised"
	check := func(a *rulesAlarm, step string, want bool) {
		t.Helper()
		open, err := a.Open()
		if err != nil || open != want {
			t.Fatalf("%s: Open() = %v, %v; want %v", step, open, err, want)
		}
		var listed []string
		for _, en := range a.list.Report().Items {
			if en.Kind == delivery.KindAlarm {
				listed = append(listed, en.Key)
			}
		}
		if want && (len(listed) != 1 || listed[0] != key) || !want && len(listed) != 0 {
			t.Fatalf("%s: listed alarms = %v, want open=%v of %s", step, listed, want, key)
		}
	}

	check(a, "before", false)
	if err := a.Raise(7); err != nil {
		t.Fatal(err)
	}
	check(a, "raised", true)
	check(&rulesAlarm{list: engine()}, "after a restart", true)
	if n, err := e.Ack(delivery.Selector{Keys: []string{key}}, "operator"); err != nil || n != 1 {
		t.Fatalf("Ack = %d, %v; want 1", n, err)
	}
	check(a, "acknowledged", false)
	if err := a.Raise(3); err != nil {
		t.Fatal(err)
	}
	check(a, "raised again", true)
	if alerts != 2 {
		t.Fatalf("alerts = %d, want one for each raise", alerts)
	}
}

// Design piece 9: rules by role reach every session in full. Real session
// manager, real request store and the real wiring; only the clock is short.
func TestRulesChangeMakesARulesRequestThroughTheWiring(t *testing.T) {
	cfg := deliveryTestConfig(t)
	proj := t.TempDir()
	agent := filepath.Join(proj, "AGENT.md")
	if err := os.WriteFile(agent, []byte("rule one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.Projects = map[string]config.ProjectConfigEntry{"p": {Dir: proj}}
	m := wireTestManager(t, cfg)
	fullID := cfg.Hostname + "-aa01"
	err := m.SaveSession(&session.Session{
		ID: "aa01", FullID: fullID, Hostname: cfg.Hostname, LaunchRole: "supervisor",
		ProjectDir: proj, State: session.StateRunning, CreatedAt: time.Now().Add(-time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	w := deliveryTestWiring()
	if err := w.openKey(cfg, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	// The passes started above write under the temp folders; give them a moment to see the cancel before the folders go.
	t.Cleanup(func() { cancel(); time.Sleep(500 * time.Millisecond) })
	d := deliveryDeps{cfg: cfg, sessions: m, firstPassDelay: 20 * time.Millisecond}
	engine, err := w.start(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	reqs := w.requestStore()
	if reqs == nil {
		t.Fatal("the wiring opened no request store")
	}
	caller := delivery.Caller{Kind: delivery.CallerDatawatch, Surface: delivery.SurfaceDaemon}
	rulesRequests := func() []delivery.RequestView {
		all, err := reqs.List(ctx, caller, delivery.RequestFilter{})
		if err != nil {
			t.Fatal(err)
		}
		var out []delivery.RequestView
		for _, v := range all {
			if v.Kind == delivery.ReqRules {
				out = append(out, v)
			}
		}
		return out
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 250; i++ {
			if ok() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", what)
	}
	enabled := filepath.Join(expandHome(cfg.DataDir), rulesDir, "rules_enabled")
	waitFor("the first pass to finish its start mark", func() bool { _, err := os.Stat(enabled); return err == nil })
	if got := rulesRequests(); len(got) != 0 {
		t.Fatalf("first pass made %d rules requests, want only the start mark", len(got))
	}
	if err := os.WriteFile(agent, []byte("rule one, changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A later start than the first pass, so the first pass cannot still be reading the old rules.
	later := d
	later.firstPassDelay = 300 * time.Millisecond
	startRequestRules(ctx, later, reqs, engine)
	waitFor("a rules request after the change", func() bool { return len(rulesRequests()) > 0 })
	got := rulesRequests()
	if len(got) != 1 || got[0].Scope.ID != fullID {
		t.Fatalf("rules requests = %+v, want one for %s", got, fullID)
	}
	versionOf := requestRulesVersion(d)
	if versionOf == nil {
		t.Fatal("the wiring gives no rules version for a scope")
	}
	version := versionOf(got[0].Scope)
	if version == "" || !strings.HasPrefix(got[0].Source.ID, version) {
		t.Errorf("request source %q does not carry the session's rules version %q", got[0].Source.ID, version)
	}
	// A further pass over unchanged rules asks for nothing more.
	startRequestRules(ctx, d, reqs, engine)
	time.Sleep(400 * time.Millisecond)
	if again := rulesRequests(); len(again) != 1 {
		t.Fatalf("a pass over unchanged rules left %d rules requests, want still one", len(again))
	}
	content, err := reqs.Content(got[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content.Detail, "rule one, changed") {
		t.Errorf("request detail lacks the changed project rule: %.200q", content.Detail)
	}
	// Changing back is a new change for a session that was given the changed rules.
	if err := os.WriteFile(agent, []byte("rule one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	startRequestRules(ctx, d, reqs, engine)
	waitFor("a second rules request after the rules changed back", func() bool { return len(rulesRequests()) > 1 })
}

// Design piece 9: rules by role reach every session in full.
func TestRulesRecipientCarriesTheVersionAlreadyRequested(t *testing.T) {
	reqs := &fakeRulesRequests{}
	_, _, err := reqs.Create(context.Background(), delivery.Caller{}, delivery.CreateInput{
		Kind: delivery.ReqRules, Role: delivery.RoleSession,
		Scope:  delivery.Scope{Kind: delivery.ScopeSession, ID: "h-aa01"},
		Source: delivery.SourceRef{Type: "rules_version", ID: "rv1.abc123:1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	list := func() []*session.Session {
		return append(rulesTestSessions(), &session.Session{FullID: "h-ee05", LaunchRole: "supervisor", State: session.StateRunning})
	}
	r := rulesRecipients{list: list, requests: reqs, src: &fakeRulesSource{text: "rule one"}, cfg: &config.Config{}}
	got, err := r.Recipients(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got[0].SessionID != "h-aa01" || got[0].Given != "rv1.abc123" || got[0].GivenAt.IsZero() {
		t.Errorf("supervisor recipient = %+v, want the version already requested and when", got[0])
	}
	if got[1].SessionID != "h-ee05" || got[1].Given != "" {
		t.Errorf("the session never asked = %+v, want no version given", got[1])
	}
}

// Definition: docs/datawatch-definitions.md, Rules request: one pass creates at most 50; the alert is raised once and stays open.
func TestRulesAlertIsRaisedOnceWhenMoreSessionsWaitThanOnePassServes(t *testing.T) {
	var sessions []*session.Session
	var titles []string
	reqs := &fakeRulesRequests{}
	now := time.Now()
	pass := delivery.RulesPass{
		Start: rulesStartFile{dir: t.TempDir()},
		Recipients: rulesRecipients{list: func() []*session.Session { return sessions },
			requests: reqs, src: &fakeRulesSource{text: "rule one"}, cfg: &config.Config{}},
		Requests: reqs, Alarm: &rulesAlarm{alert: func(n alertspkg.Notice) { title, _ := n.Text(); titles = append(titles, title) }},
		Now: func() time.Time { return now },
	}
	ctx := context.Background()
	if _, err := delivery.RunRulesPass(ctx, pass); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 52; i++ {
		sessions = append(sessions, &session.Session{FullID: fmt.Sprintf("h-%03d", i), LaunchRole: "supervisor",
			State: session.StateRunning, CreatedAt: now.Add(time.Second)})
	}
	for i, want := range []int{50, 0} {
		res, err := delivery.RunRulesPass(ctx, pass)
		if err != nil || res.Created != want || res.Waiting != 2 {
			t.Fatalf("pass %d = created %d waiting %d, %v; want %d and 2", i+1, res.Created, res.Waiting, err, want)
		}
	}
	if len(titles) != 1 || titles[0] != "Rules changed for many sessions" {
		t.Fatalf("alerts = %q, want one", titles)
	}
}

// Definition: docs/datawatch-definitions.md, Rules request: the alert Rules changed for many sessions is raised by the daemon.
func TestRulesAlertReachesTheDaemonAlertThroughTheWiring(t *testing.T) {
	cfg := deliveryTestConfig(t)
	proj := t.TempDir()
	agent := filepath.Join(proj, "AGENT.md")
	if err := os.WriteFile(agent, []byte("rule one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.Projects = map[string]config.ProjectConfigEntry{"p": {Dir: proj}}
	m := wireTestManager(t, cfg)
	for i := 0; i < 51; i++ {
		id := fmt.Sprintf("b%03d", i)
		if err := m.SaveSession(&session.Session{ID: id, FullID: cfg.Hostname + "-" + id, Hostname: cfg.Hostname, LaunchRole: "supervisor",
			ProjectDir: proj, State: session.StateRunning, CreatedAt: time.Now().Add(-time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	w := deliveryTestWiring()
	if err := w.openKey(cfg, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); time.Sleep(500 * time.Millisecond) })
	titles := make(chan string, 100)
	d := deliveryDeps{cfg: cfg, sessions: m, firstPassDelay: 20 * time.Millisecond,
		alert: func(n alertspkg.Notice) {
			title, _ := n.Text()
			select {
			case titles <- title:
			default:
			}
		}}
	engine, err := w.start(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	enabled := filepath.Join(expandHome(cfg.DataDir), rulesDir, "rules_enabled")
	for i := 0; ; i++ {
		if _, err := os.Stat(enabled); err == nil {
			break
		}
		if i > 250 {
			t.Fatal("no start mark")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := os.WriteFile(agent, []byte("rule one, changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	later := d
	later.firstPassDelay = 300 * time.Millisecond
	startRequestRules(ctx, later, w.requestStore(), engine)
	deadline := time.After(20 * time.Second)
	for {
		select {
		case title := <-titles:
			if strings.Contains(title, "Rules changed for many sessions") {
				return
			}
		case <-deadline:
			t.Fatal("the daemon alert never got the many-sessions title")
		}
	}
}
