package main

import (
	"context"
	"testing"
	"time"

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
	if len(got) != 2 || got[0].SessionID != "h-aa01" || got[1].SessionID != "h-bb02" {
		t.Fatalf("recipients = %+v, want the supervisor and builder sessions only", got)
	}
	if got[0].Role != "supervisor" || got[0].Given != "" || len(got[0].Uncovered) != 0 {
		t.Errorf("supervisor recipient = %+v", got[0])
	}
	if len(got[1].Uncovered) != 1 || got[1].Uncovered[0] != "builder" {
		t.Errorf("builder has no rule item, so it is uncovered: %+v", got[1].Uncovered)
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
	a := &rulesAlarm{list: e, alert: func(string, string) { alerts++ }}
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
