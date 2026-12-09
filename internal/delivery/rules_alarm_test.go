package delivery

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// listedRulesAlarm stands in for the daemon's alarm, which lives in package main.
type listedRulesAlarm struct {
	e      *Engine
	raised []int
}

func (a *listedRulesAlarm) Open() (bool, error) {
	for _, en := range a.e.Report().Items {
		if en.Kind == KindAlarm && en.ID == "requests_rules_over_limit" {
			return true, nil
		}
	}
	return false, nil
}

func (a *listedRulesAlarm) Raise(waiting int) error {
	a.raised = append(a.raised, waiting)
	return a.e.Record(Candidate{Kind: KindAlarm, ID: "requests_rules_over_limit", State: alarmState,
		Problem: alarmReason, Sticky: true, WaitsOn: WaitsOnOperator})
}

// docs/howto/requests.md, rules requests: acknowledging the alarm lets the next look continue.
func TestRulesAlarmAcknowledgedLetsTheNextLookContinue(t *testing.T) {
	ctx := context.Background()
	f := newReqFx(t, testKey(1))
	e, err := New(Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	alarm := &listedRulesAlarm{e: e}
	recips := &fixedRecipients{}
	pass := RulesPass{Start: &memRulesStart{}, Recipients: recips, Requests: f.s, Alarm: alarm,
		Now: func() time.Time { return f.now }}
	look := func(step string, created, waiting int) {
		t.Helper()
		res, err := RunRulesPass(ctx, pass)
		if err != nil || res.Created != created || res.Waiting != waiting {
			t.Fatalf("%s: created %d, waiting %d, %v; want %d and %d", step, res.Created, res.Waiting, err, created, waiting)
		}
	}
	ack := func() {
		t.Helper()
		if _, err := e.Ack(Selector{Keys: []string{"alarm:requests_rules_over_limit:raised"}}, "operator"); err != nil {
			t.Fatal(err)
		}
	}

	look("first look ever", 0, 0)
	read := RuleInput{ID: "rules", Read: func(context.Context) ([]RuleItem, error) {
		return []RuleItem{{ID: "rule-1", AllRoles: true, Text: "a rule"}}, nil
	}}
	for i := range 2*maxNewPerPass + 20 {
		sid := fmt.Sprintf("s-%03d", i)
		f.sessions.add(sid, "claude-code")
		recips.list = append(recips.list, RulesRecipient{SessionID: sid, Role: "supervisor", Project: "datawatch",
			Started: f.now.Add(time.Minute), Inputs: []RuleInput{read}})
	}

	look("120 due", maxNewPerPass, 70)
	look("alarm open", 0, 70)
	ack()
	look("after the first acknowledge", maxNewPerPass, 20)
	look("alarm open again", 0, 20)
	ack()
	look("after the second acknowledge", 20, 0)
	if open, _ := alarm.Open(); open || fmt.Sprint(alarm.raised) != "[70 20]" {
		t.Fatalf("open = %v, raised = %v; want closed and one raise for 70 and one for 20", open, alarm.raised)
	}
}
