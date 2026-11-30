package acceptance

import (
	"context"
	"strings"
	"testing"
)

// A person's counted "the list does not cover the ask" is not overruled by a
// reviewer, and a claim does not erase it.
func TestAPersonsSayThatTheListFallsShortStands(t *testing.T) {
	m := listWorld(t, completeList())
	if err := m.svc.NoteHolder("r1", "w1"); err != nil {
		t.Fatal(err)
	}
	say := func(by Caller, ok bool) {
		l := must[*List](t)(m.svc.Get("r1"))
		must[*List](t)(m.svc.Confirm("r1", coverageItem, ok, "about coverage", "", l.Hash(), by))
	}
	say(operator, false)
	wantStatus(t, m.work("r1", "c1"), StatusNotReviewed)
	say(worker, true)
	wantStatus(t, m.work("r1", "c1"), StatusNotReviewed)
	say(shadow, true) // a session does not overrule the operator
	wantStatus(t, m.work("r1", "c1"), StatusNotReviewed)
	say(operator, true)
	wantStatus(t, m.work("r1", "c1"), StatusDone)
}

func TestARefusalOfTheChangesStands(t *testing.T) {
	for name, later := range map[string]Caller{"a claim": worker, "a session": shadow} {
		t.Run(name, func(t *testing.T) {
			m := changedWorld(t, true, EditInput{Upsert: []Item{reworded()}})
			m.back.replies["change_review"] = changesJSON(EffectKeeps, "j")
			m.cover("r1")
			m.seen(operator, false)
			wantStatus(t, m.work("r1", "c1"), StatusChangedList)
			m.seen(later, true)
			wantStatus(t, m.work("r1", "c1"), StatusChangedList)
			m.seen(operator, true)
			wantStatus(t, m.work("r1", "c1"), StatusDone)
		})
	}
}

func TestAClaimDoesNotReplaceAnAnswerThatCounts(t *testing.T) {
	w := newWorld(t)
	w.frozen("r1", "bug", oneAsk, fix())
	if err := w.svc.NoteHolder("r1", "w1"); err != nil {
		t.Fatal(err)
	}
	l := w.cover("r1")
	l = must[*List](t)(w.svc.Confirm("r1", coverageItem, false, "not covered", "", l.Hash(), worker))
	if !covered(l) || !l.Coverage.Counts || l.History[len(l.History)-1].By.SessionID != "w1" {
		t.Fatalf("%+v %+v", l.Coverage, l.History)
	}
}

// operatorWords runs a list holding the operator's own sentence as an item,
// changes it after the start and returns how it then reads, after a reviewer
// and a session that both call the change harmless.
func operatorWords(t *testing.T, later string, edit func(l *List) EditInput) Rollup {
	ctx := context.Background()
	m := newModelWorld(t)
	m.back.allMet = true
	m.back.replies["list_check"] = listJSON(true, []string{}, askAnswer(1, true, "j"), askAnswer(2, true, "j"))
	l := m.frozen("r1", "x", twoAsks, Item{ID: "j", Statement: "the export works", From: "Make the export work", Method: MethodReview})
	if err := m.svc.NoteHolder("r1", "w1"); err != nil {
		t.Fatal(err)
	}
	if later != "" {
		m.back.replies["list_check"] = listJSON(true, []string{}, askAnswer(1, true, "j"), askAnswer(2, true, "j"), askAnswer(3, true, "j"))
		must[*List](t)(m.svc.AddAskWords("r1", later, operator))
		l = must[*List](t)(m.svc.Edit(ctx, EditInput{RequestID: "r1", NeededBy: &m.now, Upsert: nil, Words: "seen"}, operator))
	}
	in := edit(l)
	in.RequestID, in.Words = "r1", "tidy"
	l = must[*List](t)(m.svc.Edit(ctx, in, worker))
	ids := append(append([]string(nil), l.ChangesSinceFirst().Added...), l.ChangesSinceFirst().Altered...)
	m.back.replies["change_review"] = changesJSON(EffectKeeps, ids...)
	for _, it := range l.Items {
		if it.Method == MethodConfirm {
			must[*List](t)(m.svc.Confirm("r1", it.ID, true, "yes", "", "", operator))
		}
	}
	m.cover("r1")
	m.work("r1", "c1")
	m.seen(shadow, true)
	return Read(m.work("r1", "c1"))
}

func TestRewritingOrDroppingTheOperatorsWordsGoesToTheOperator(t *testing.T) {
	const keep, more = "Keep the old files", "Also log every row"
	cases := map[string]struct {
		later string
		edit  func(*List) EditInput
		want  string
	}{
		"their sentence is reworded": {"", func(*List) EditInput {
			return EditInput{Upsert: []Item{{ID: askItemID(keep), Statement: "some old files remain", From: keep, Method: MethodConfirm}}}
		}, "rewrites the words of the ask"},
		"their later words are dropped": {more, func(*List) EditInput {
			return EditInput{Remove: []string{askItemID(more)}}
		}, "no item is left for"},
		"their later words are reworded": {more, func(*List) EditInput {
			return EditInput{Upsert: []Item{{ID: askItemID(more), Statement: "log something", From: more, Method: MethodConfirm}}}
		}, "rewrites the words of the ask"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := operatorWords(t, c.later, c.edit)
			if r.Done || !strings.Contains(r.ForOperator, c.want) {
				t.Fatalf("done=%v for operator %q", r.Done, r.ForOperator)
			}
		})
	}
}
