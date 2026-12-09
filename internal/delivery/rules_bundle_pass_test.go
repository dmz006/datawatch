package delivery

import (
	"context"
	"testing"
	"time"
)

type memRulesStart struct{ saved *RulesStartMark }

func (m *memRulesStart) EnabledBefore() (bool, error) { return m.saved != nil, nil }

func (m *memRulesStart) Load() (RulesStartMark, bool, error) {
	if m.saved == nil {
		return RulesStartMark{}, false, nil
	}
	return *m.saved, true, nil
}

func (m *memRulesStart) Save(mk RulesStartMark) error {
	m.saved = &mk
	return nil
}

type fixedRecipients struct{ list []RulesRecipient }

func (f *fixedRecipients) Recipients(context.Context) ([]RulesRecipient, error) { return f.list, nil }

type passAlarm struct{ raised int }

func (a *passAlarm) Open() (bool, error) { return false, nil }

func (a *passAlarm) Raise(waiting int) error {
	a.raised += waiting
	return nil
}

// Delivery 6 split B01: one rule edit asks each live session once, on the real request store.
func TestRulesOneEditAsksEachLiveSessionOnce(t *testing.T) {
	ctx := context.Background()
	f := newReqFx(t, testKey(1))
	items := []RuleItem{
		{ID: "rule-dw", Project: "datawatch", AllRoles: true, Text: "keep datawatch rules"},
		{ID: "rule-other", Project: "other", AllRoles: true, Text: "other project rule"},
	}
	read := RuleInput{ID: "rules", Read: func(context.Context) ([]RuleItem, error) { return items, nil }}
	early := f.now.Add(-48 * time.Hour)
	for _, sid := range []string{"dw-1", "dw-2"} {
		f.sessions.add(sid, "claude-code")
	}
	recips := &fixedRecipients{list: []RulesRecipient{
		{SessionID: "dw-1", Role: "worker", Project: "datawatch", Started: early, Inputs: []RuleInput{read}},
		{SessionID: "dw-2", Role: "supervisor", Project: "datawatch", Started: early, Inputs: []RuleInput{read}},
	}}
	start := &memRulesStart{}
	alarm := &passAlarm{}
	pass := func() RulesPassResult {
		t.Helper()
		res, err := RunRulesPass(ctx, RulesPass{Start: start, Recipients: recips, Requests: f.s, Alarm: alarm,
			Now: func() time.Time { return f.now }})
		if err != nil {
			t.Fatalf("pass: %v", err)
		}
		return res
	}
	rulesFor := func(sid string) []RequestView {
		t.Helper()
		all, err := f.s.List(ctx, rulesPassCaller, RequestFilter{})
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		var out []RequestView
		for _, v := range all {
			if v.Kind == ReqRules && v.Scope.ID == sid {
				out = append(out, v)
			}
		}
		return out
	}
	versionOf := func(role, project string) string {
		t.Helper()
		b, err := BuildRulesBundle(ctx, []RuleInput{read}, nil, role, project)
		if err != nil {
			t.Fatalf("bundle: %v", err)
		}
		return b.Version
	}

	verA := versionOf("worker", "datawatch")
	if res := pass(); res.Created != 0 {
		t.Fatalf("first pass asked %d sessions; the start mark is only a baseline", res.Created)
	}
	items[1].Text = "other project rule, edited"
	if res := pass(); res.Created != 0 {
		t.Fatalf("another project's edit asked %d sessions, want 0", res.Created)
	}
	items[0].Text = "datawatch rules, version B"
	verB := versionOf("worker", "datawatch")
	if res := pass(); res.Created != 2 {
		t.Fatalf("edit to B asked %d sessions, want 2", res.Created)
	}
	f.run(2 * time.Hour)
	first := rulesFor("dw-1")[0]
	if got := f.listed()[first.ID].Problem; got != WhyTakeByPassed {
		t.Fatalf("unfetched request after its take-by time: problem %q, want %q", got, WhyTakeByPassed)
	}

	items[0].Text = "keep datawatch rules"
	if res := pass(); res.Created != 2 {
		t.Fatalf("edit back to A asked %d sessions, want 2", res.Created)
	}
	if res := pass(); res.Created != 0 {
		t.Fatalf("unchanged rules asked %d sessions, want 0", res.Created)
	}

	f.sessions.add("dw-3", "claude-code")
	recips.list = append(recips.list, RulesRecipient{SessionID: "dw-3", Role: "worker", Project: "datawatch",
		Started: f.now, Given: verB, GivenAt: f.now, Inputs: []RuleInput{read}})
	res := pass()
	if res.Created != 1 {
		t.Fatalf("new holder with older version asked %d, want 1", res.Created)
	}
	for _, c := range res.Candidates {
		if c.ID == "dw-3" {
			t.Fatalf("holder given the older version is flagged after its request: %+v", c)
		}
	}

	f.reopen()
	if res := pass(); res.Created != 0 {
		t.Fatalf("pass after reopen asked %d sessions, want 0", res.Created)
	}
	for sid, want := range map[string]int{"dw-1": 2, "dw-2": 2, "dw-3": 1} {
		if got := len(rulesFor(sid)); got != want {
			t.Fatalf("%s asked %d times, want %d", sid, got, want)
		}
	}
	byChange := map[int]string{}
	for _, v := range rulesFor("dw-1") {
		version, change, ok := RulesRequestVersion(v.Request)
		if !ok {
			t.Fatalf("request %s has an unreadable rules source %q", v.ID, v.Source.ID)
		}
		byChange[change] = version
	}
	if byChange[1] != verB || byChange[2] != verA {
		t.Fatalf("dw-1 changes = %v, want change 1 = B and change 2 = A", byChange)
	}
}

// Source: Delivery 6, rules requests tell a session of changed rules; with none there is nothing to tell.
func TestRulesPassAsksNothingOfASessionWithNoRules(t *testing.T) {
	ctx := context.Background()
	f := newReqFx(t, testKey(1))
	items := []RuleItem{{ID: "rule-sup", Roles: []string{"supervisor"}, Text: "supervisors only"}}
	read := RuleInput{ID: "rules", Read: func(context.Context) ([]RuleItem, error) { return items, nil }}
	recips := &fixedRecipients{}
	start := &memRulesStart{}
	pass := func() RulesPassResult {
		t.Helper()
		res, err := RunRulesPass(ctx, RulesPass{Start: start, Recipients: recips, Requests: f.s, Alarm: &passAlarm{},
			Now: func() time.Time { return f.now }})
		if err != nil {
			t.Fatalf("pass: %v", err)
		}
		return res
	}
	listed := func(res RulesPassResult, sid string) bool {
		for _, c := range res.Candidates {
			if c.ID == sid {
				return true
			}
		}
		return false
	}
	pass() // the start mark

	for _, sid := range []string{"new-worker", "new-sup"} {
		f.sessions.add(sid, "claude-code")
	}
	later := f.now.Add(time.Minute)
	recips.list = []RulesRecipient{
		{SessionID: "new-worker", Role: "worker", Started: later, Inputs: []RuleInput{read}, Uncovered: []string{"worker"}},
		{SessionID: "new-sup", Role: "supervisor", Started: later, Inputs: []RuleInput{read}},
	}
	for i := 0; i < 2; i++ {
		res := pass()
		if want := 1 - i; res.Created != want {
			t.Fatalf("pass %d created %d requests, want %d (the supervisor's, once)", i, res.Created, want)
		}
		if listed(res, "new-worker") {
			t.Fatalf("pass %d lists a session that has no rules to get: %+v", i, res.Candidates)
		}
	}

	items = append(items, RuleItem{ID: "rule-all", AllRoles: true, Text: "now everyone has one"})
	if res := pass(); res.Created != 2 {
		t.Fatalf("a first rule for the role created %d requests, want 2", res.Created)
	}
	all, err := f.s.List(ctx, rulesPassCaller, RequestFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	asked := 0
	for _, v := range all {
		if v.Kind == ReqRules && v.Scope.ID == "new-worker" {
			asked++
		}
	}
	if asked != 1 {
		t.Fatalf("new-worker was asked %d times, want 1", asked)
	}

	items = items[:1]
	if res := pass(); res.Created != 2 {
		t.Fatalf("removing the worker's only rule created %d requests, want 2", res.Created)
	}
}
