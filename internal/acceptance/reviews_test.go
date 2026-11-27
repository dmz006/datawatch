package acceptance

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func yes() *bool { v := true; return &v }
func no() *bool  { v := false; return &v }

func askAnswer(n int, covered bool, items ...string) map[string]any {
	return map[string]any{"n": n, "covered": covered, "items": items}
}

func listJSON(satisfies any, missing any, asks ...map[string]any) string {
	m := map[string]any{"asks": asks, "weak": []any{}}
	if satisfies != nil {
		m["satisfies"] = satisfies
	}
	if missing != nil {
		m["missing"] = missing
	}
	return asJSON(m)
}

func completeList() string { return listJSON(true, []string{}, askAnswer(1, true, "j")) }

// listWorld has one met review item and nothing but coverage missing.
func listWorld(t *testing.T, listReply string) *modelWorld {
	m := newModelWorld(t)
	m.back.replies["review"] = judgeJSON(answer("j", "met", goodCite()))
	m.back.replies["list_check"] = listReply
	m.frozen("r1", "x", oneAsk, judged())
	return m
}

func TestTheReviewerCanFindThatTheListCoversTheAsk(t *testing.T) {
	m := listWorld(t, completeList())
	l := m.work("r1", "c1")
	wantStatus(t, l, StatusDone)
	m.work("r1", "c1")
	if m.back.count("list_check") != 1 || len(l.ListChecks) != 1 || !l.ListChecks[0].Complete || l.ReviewedHash != l.Hash() {
		t.Fatalf("%d %+v", m.back.count("list_check"), l.ListChecks)
	}
}

func TestAnythingLessThanAFullAnswerLeavesTheListNotReviewed(t *testing.T) {
	for name, reply := range map[string]string{
		"something is missing":       listJSON(true, []string{"also move the old files"}, askAnswer(1, true, "j")),
		"no missing field":           listJSON(true, nil, askAnswer(1, true, "j")),
		"no satisfies field":         listJSON(nil, []string{}, askAnswer(1, true, "j")),
		"would not satisfy the ask":  listJSON(false, []string{}, askAnswer(1, true, "j")),
		"a sentence is not answered": listJSON(true, []string{}),
		"an unknown sentence":        listJSON(true, []string{}, askAnswer(1, true, "j"), askAnswer(2, true, "j")),
		"not covered":                listJSON(true, []string{}, askAnswer(1, false)),
		"covered by nothing":         listJSON(true, []string{}, askAnswer(1, true)),
		"covered by an unknown item": listJSON(true, []string{}, askAnswer(1, true, "nope")),
		"a weak item":                asJSON(map[string]any{"asks": []any{askAnswer(1, true, "j")}, "missing": []string{}, "satisfies": true, "weak": []any{map[string]any{"item": "j", "why": "passes on a file name"}}}),
		"broken":                     "looks complete to me",
	} {
		t.Run(name, func(t *testing.T) {
			m := listWorld(t, reply)
			wantStatus(t, m.work("r1", "c1"), StatusNotReviewed)
		})
	}
}

func TestAReviewerThatFoundAGapCannotBeShoppedAway(t *testing.T) {
	m := listWorld(t, listJSON(true, []string{"also move the old files"}, askAnswer(1, true, "j")))
	m.work("r1", "c1")
	m.work("r1", "c1")
	if m.back.count("list_check") != 1 {
		t.Fatalf("calls %d", m.back.count("list_check"))
	}
	*m.model = "sonnet"
	m.back.replies["list_check"] = completeList()
	l := m.work("r1", "c1")
	wantStatus(t, l, StatusNotReviewed)
	if m.back.count("list_check") != 2 {
		t.Fatalf("calls %d", m.back.count("list_check"))
	}
}

func TestAFailedListCheckIsRetriedWithinTheLimit(t *testing.T) {
	m := listWorld(t, "broken")
	for range 6 {
		wantStatus(t, m.work("r1", "c1"), StatusNotReviewed)
	}
	if m.back.count("list_check") != 3 {
		t.Fatalf("calls %d", m.back.count("list_check"))
	}
}

func TestNoListCheckWhileAnItemIsOpenOrForADelivery(t *testing.T) {
	m := listWorld(t, completeList())
	m.back.replies["review"] = judgeJSON(answer("j", "not_met"))
	wantStatus(t, m.work("r1", "c1"), StatusNotMet)
	if m.back.count("list_check") != 0 {
		t.Fatal("list check on an unmet list")
	}
	d := newModelWorld(t)
	l := must[*List](t)(d.svc.Edit(context.Background(), EditInput{RequestID: "m1", Source: "message", SourceKnown: true, Ask: "tell them"}, operator))
	must[*List](t)(d.svc.Freeze(context.Background(), "m1", l.Hash(), operator, ""))
	d.work("m1", "c1")
	if len(d.back.calls) != 0 {
		t.Fatalf("a message cost %d model runs", len(d.back.calls))
	}
}

func TestADraftCanBeCheckedBeforeItIsFixed(t *testing.T) {
	m := newModelWorld(t)
	m.back.replies["list_check"] = completeList()
	must[*List](t)(m.svc.Edit(context.Background(), EditInput{RequestID: "r1", Source: "x", Ask: oneAsk, Upsert: []Item{judged()}}, operator))
	l := must[*List](t)(m.svc.CheckList(context.Background(), "r1"))
	if l.ReviewedHash != l.Hash() || l.Frozen() {
		t.Fatalf("%+v", l.ListChecks)
	}
	m.wire(false)
	if _, err := m.svc.CheckList(context.Background(), "r1"); !errors.Is(err, ErrNoReviewer) {
		t.Fatalf("%v", err)
	}
}

func changesJSON(effect string, ids ...string) string {
	var a []map[string]any
	for _, id := range ids {
		a = append(a, map[string]any{"id": id, "effect": effect, "why": "stand-in"})
	}
	return asJSON(map[string]any{"changes": a})
}

// reworded is the judged item with another wording: not weaker by any rule
// datawatch can apply itself.
func reworded() Item {
	it := judged()
	it.Statement = "the report answers every part of the question"
	return it
}

func changedWorld(t *testing.T, withReviewer bool, edit EditInput) *modelWorld {
	m := newModelWorld(t)
	m.back.allMet = true
	m.back.replies["list_check"] = listJSON(true, []string{}, askAnswer(1, true, "j"))
	if !withReviewer {
		m.wire(false)
	}
	m.frozen("r1", "x", oneAsk, judged(), judged2())
	if err := m.svc.NoteHolder("r1", "w1"); err != nil {
		t.Fatal(err)
	}
	edit.RequestID, edit.Words = "r1", "changed"
	must[*List](t)(m.svc.Edit(context.Background(), edit, worker))
	return m
}

func (m *modelWorld) seen(by Caller, ok bool) *List {
	m.t.Helper()
	l := must[*List](m.t)(m.svc.Get("r1"))
	return must[*List](m.t)(m.svc.Confirm("r1", changesItem, ok, "I reviewed the changes", "", l.Hash(), by))
}

func TestAChangeNobodyReviewedIsNotDone(t *testing.T) {
	m := changedWorld(t, false, EditInput{Upsert: []Item{{ID: "j", Statement: "the report answers every part", From: oneAsk, Method: MethodReview}}})
	m.cover("r1")
	for _, id := range []string{"j", "k"} {
		must[*List](t)(m.svc.Accept("r1", id, "no reviewer", "ok", "", operator))
	}
	wantStatus(t, m.work("r1", "c1"), StatusChangedList)
	// The worker's own review is a claim.
	m.seen(worker, true)
	wantStatus(t, m.work("r1", "c1"), StatusChangedList)
	// Someone other than the worker reviews it.
	m.seen(shadow, true)
	l := m.work("r1", "c1")
	wantStatus(t, l, StatusDoneAccepted)
	if !strings.Contains(strings.Join(Read(l).Reasons, " "), "altered j") {
		t.Fatalf("the change is no longer shown: %v", Read(l).Reasons)
	}
	// A refusal stands.
	m.seen(operator, false)
	wantStatus(t, m.work("r1", "c1"), StatusChangedList)
}

func TestTheReviewerCanClearAChangeThatKeepsTheRequest(t *testing.T) {
	m := changedWorld(t, true, EditInput{Upsert: []Item{reworded()}})
	m.back.replies["change_review"] = changesJSON(EffectKeeps, "j")
	m.cover("r1")
	l := m.work("r1", "c1")
	wantStatus(t, l, StatusDone)
	if m.back.count("change_review") != 1 {
		t.Fatalf("calls %d", m.back.count("change_review"))
	}
	p := m.back.calls[len(m.back.calls)-1].Prompt
	if !strings.Contains(p, "the report answers the question") || !strings.Contains(p, "every part of the question") {
		t.Fatal("the reviewer was not shown the item before and after")
	}
	// A further change needs a further review.
	other := reworded()
	other.Statement = "the report mentions the question"
	m.back.replies["change_review"] = changesJSON(EffectCannotTell, "j")
	must[*List](t)(m.svc.Edit(context.Background(), EditInput{RequestID: "r1", Upsert: []Item{other}, Words: "again"}, worker))
	m.cover("r1")
	wantStatus(t, m.work("r1", "c1"), StatusChangedList)
}

func TestAChangeThatReducesTheRequestGoesToTheOperator(t *testing.T) {
	m := changedWorld(t, true, EditInput{Upsert: []Item{reworded()}})
	m.back.replies["change_review"] = changesJSON(EffectReduces, "j")
	m.cover("r1")
	l := m.work("r1", "c1")
	wantStatus(t, l, StatusChangedList)
	if !strings.Contains(Read(l).ForOperator, "j") {
		t.Fatalf("%+v", Read(l))
	}
	if ov := must[Overview](t)(m.svc.Overview()); !strings.Contains(ov.Lists[0].Yours, "j") {
		t.Fatalf("not on the operator's list: %+v", ov.Lists)
	}
	m.seen(shadow, true) // a session may not approve a reduction
	wantStatus(t, m.work("r1", "c1"), StatusChangedList)
	// Another reviewer calling it harmless does not undo the first.
	*m.model, m.back.replies["change_review"] = "sonnet", changesJSON(EffectKeeps, "j")
	wantStatus(t, m.work("r1", "c1"), StatusChangedList)
	m.seen(operator, true)
	wantStatus(t, m.work("r1", "c1"), StatusDone)
}

func TestARemovedOrWeakenedItemGoesToTheOperatorWhateverAModelSays(t *testing.T) {
	easy := Item{ID: "j", Statement: "looks fine", From: oneAsk, Method: MethodConfirm}
	for name, edit := range map[string]EditInput{
		"removed":                  {Remove: []string{"k"}},
		"turned into a confirm":    {Upsert: []Item{easy}},
		"moved to another place":   {Upsert: []Item{{ID: "j", Statement: "the report answers the question", From: oneAsk, Method: MethodReview, Effect: "a scratch file"}}},
		"quotes less of the words": {Upsert: []Item{{ID: "j", Statement: "the report answers the question", From: "Make the export", Method: MethodReview}}},
	} {
		t.Run(name, func(t *testing.T) {
			m := changedWorld(t, true, edit)
			m.back.replies["change_review"] = changesJSON(EffectKeeps, "j")
			m.back.replies["list_check"] = listJSON(true, []string{}, askAnswer(1, true, "j"))
			l := must[*List](t)(m.svc.Get("r1"))
			if _, it := l.item("j"); it.Method == MethodConfirm {
				must[*List](t)(m.svc.Confirm("r1", "j", true, "fine", "", "", operator))
			}
			m.cover("r1")
			l = m.work("r1", "c1")
			if r := Read(l); r.Done || r.ForOperator == "" {
				t.Fatalf("%+v", r)
			}
			if m.back.count("change_review") != 0 {
				t.Fatal("a model was asked about a change that is the operator's")
			}
			m.seen(shadow, true)
			if Read(m.work("r1", "c1")).Done {
				t.Fatal("a session approved a reduction")
			}
		})
	}
}

func TestAnIncompleteChangeReviewClearsNothing(t *testing.T) {
	m := changedWorld(t, true, EditInput{Upsert: []Item{reworded()}})
	m.back.replies["change_review"] = changesJSON(EffectKeeps)
	m.cover("r1")
	wantStatus(t, m.work("r1", "c1"), StatusChangedList)
}

func TestReviewingTheChangesNeedsTheHashAndAChange(t *testing.T) {
	m := newModelWorld(t)
	m.frozen("r1", "x", oneAsk, judged())
	l := must[*List](t)(m.svc.Get("r1"))
	for _, hash := range []string{"", l.Hash()} {
		if _, err := m.svc.Confirm("r1", changesItem, true, "ok", "", hash, operator); !errors.Is(err, ErrInvalid) {
			t.Fatalf("hash %q: %v", hash, err)
		}
	}
	if _, err := m.svc.Edit(context.Background(), EditInput{RequestID: "r1", Upsert: []Item{{ID: changesItem, Statement: "s", Method: MethodConfirm}}, Words: "x"}, operator); !errors.Is(err, ErrInvalid) {
		t.Fatalf("reserved id: %v", err)
	}
}

// A default datawatch gave, weakened before the list was fixed, is compared
// with what datawatch gave and not with the weakened copy.
func TestADaemonDefaultWeakenedBeforeTheStartGoesToTheOperator(t *testing.T) {
	ctx := context.Background()
	m := newModelWorld(t)
	m.back.allMet = true
	m.back.replies["list_check"] = listJSON(true, []string{}, askAnswer(1, true, "i"))
	m.back.replies["change_review"] = changesJSON(EffectKeeps, "d-live-state")
	own := Item{ID: "i", Statement: "the export works", From: oneAsk, Method: MethodReview}
	must[*List](t)(m.svc.Edit(ctx, EditInput{RequestID: "r1", Source: "bug", SourceKnown: true, Ask: oneAsk, Upsert: []Item{own}}, operator))
	l := must[*List](t)(m.svc.Edit(ctx, EditInput{RequestID: "r1", Remove: []string{"d-connected"},
		Upsert: []Item{{ID: "d-live-state", Statement: "fine", Method: MethodConfirm}}}, operator))
	must[*List](t)(m.svc.Freeze(ctx, "r1", l.Hash(), operator, "start"))
	must[*List](t)(m.svc.Confirm("r1", "d-live-state", true, "yes", "", "", operator))
	m.cover("r1")
	r := Read(m.work("r1", "c1"))
	if r.Done || !strings.Contains(r.ForOperator, "d-live-state: it is checked another way") {
		t.Fatalf("%+v", r)
	}
}
