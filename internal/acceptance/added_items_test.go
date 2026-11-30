package acceptance

import (
	"context"
	"strings"
	"testing"
)

// addedWorld is a fixed list with one confirm item; edit is made by the worker.
func addedWorld(t *testing.T, edits ...EditInput) *world {
	t.Helper()
	w := newWorld(t)
	w.frozen("r1", "x", oneAsk, Item{ID: "c", Statement: "I read the result", From: oneAsk, Method: MethodConfirm})
	if err := w.svc.NoteHolder("r1", "w1"); err != nil {
		t.Fatal(err)
	}
	for _, e := range edits {
		e.RequestID, e.Words = "r1", "changed"
		must[*List](t)(w.svc.Edit(context.Background(), e, worker))
	}
	return w
}

func addItem(id, statement string) EditInput {
	return EditInput{Upsert: []Item{{ID: id, Statement: statement, Method: MethodConfirm}}}
}

// answered has the operator confirm every item and that the list covers the ask.
func (w *world) answered() *List {
	w.t.Helper()
	for _, it := range must[*List](w.t)(w.svc.Get("r1")).Items {
		must[*List](w.t)(w.svc.Confirm("r1", it.ID, true, "yes", "", "", operator))
	}
	return w.cover("r1")
}

// Adding items needs no review of the changes. The addition stays shown.
func TestAddedItemsNeedNoReview(t *testing.T) {
	w := addedWorld(t, addItem("more", "the files are listed"), addItem("most", "the rows are counted"))
	l := w.answered()
	wantStatus(t, l, StatusDone)
	if got := strings.Join(Read(l).Reasons, " "); !strings.Contains(got, "added more") || !strings.Contains(got, "added most") {
		t.Fatalf("the additions are no longer shown: %v", Read(l).Reasons)
	}
	if l.ChangesSeen != nil || Read(l).ForOperator != "" {
		t.Fatalf("%+v", Read(l))
	}
}

// An added item still has to be met like any other.
func TestAnAddedItemStillHasToBeMet(t *testing.T) {
	w := addedWorld(t, addItem("more", "the files are listed"))
	must[*List](t)(w.svc.Confirm("r1", "c", true, "yes", "", "", operator))
	l := w.cover("r1")
	if Read(l).Done {
		t.Fatalf("%+v", Read(l))
	}
}

// Anything more than adding is still reviewed.
func TestOnlyAPureAdditionNeedsNoReview(t *testing.T) {
	alternative := func(s string) []EditInput { return []EditInput{addItem("more", s)} }
	weaker := EditInput{Upsert: []Item{{ID: "more", Statement: "looks fine", Method: MethodConfirm}}}
	first := EditInput{Upsert: []Item{{ID: "more", Statement: "the files are listed", From: oneAsk, Method: MethodReview, Effect: "work"}}}
	for name, edits := range map[string][]EditInput{
		"an added or":                              alternative("the files are listed or the old list is kept"),
		"an added Otherwise":                       alternative("Otherwise a note is left"),
		"an added else":                            alternative("the files are listed, else nothing"),
		"failing that":                             alternative("the files are listed; failing that, a note"),
		"an item added later and then weakened":    {first, weaker},
		"an item added later and then removed":     {addItem("more", "a"), addItem("most", "b"), {Remove: []string{"more"}}},
		"an addition beside a removed first item":  {addItem("more", "a"), {Remove: []string{"c"}}},
		"an addition beside a reworded first item": {addItem("more", "a"), {Upsert: []Item{{ID: "c", Statement: "I saw something", From: oneAsk, Method: MethodConfirm}}}},
		"new words in the ask":                     {{AddAsk: "Keep the old files"}, addItem("more", "the files are listed")},
		"new words answered by the worker's item": {
			{AddAsk: "Keep the old files"},
			{Remove: []string{askItemID("Keep the old files")}, Upsert: []Item{{ID: "mine", Statement: "fine", From: "Keep the old files", Method: MethodConfirm}}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := addedWorld(t, edits...)
			l := w.answered()
			wantStatus(t, l, StatusChangedList)
		})
	}
}

// A counted no on the changes is not escaped by adding one more item.
func TestARefusalOfTheChangesIsNotEscapedByAddingAnItem(t *testing.T) {
	w := addedWorld(t, addItem("more", "the files are listed"))
	l := must[*List](t)(w.svc.Get("r1"))
	must[*List](t)(w.svc.Confirm("r1", changesItem, false, "not that", "", l.Hash(), operator))
	wantStatus(t, w.answered(), StatusChangedList)
	must[*List](t)(w.svc.Edit(context.Background(), EditInput{RequestID: "r1", Upsert: addItem("most", "the rows are counted").Upsert, Words: "another"}, worker))
	wantStatus(t, w.answered(), StatusChangedList)
	// Only a counted yes ends it.
	l = must[*List](t)(w.svc.Get("r1"))
	wantStatus(t, must[*List](t)(w.svc.Confirm("r1", changesItem, true, "now it is right", "", l.Hash(), operator)), StatusDone)
}

// A change to a check's method, place, quoted words or proof is reviewed even
// when it asks for more.
func TestAStrongerCheckIsReviewedToo(t *testing.T) {
	base := Item{ID: "s", Statement: "the notes file says done", From: "Make the export", Method: MethodReview, Effect: "work"}
	for name, change := range map[string]func(*Item){
		"method": func(it *Item) {
			it.Method, it.State = "state:file", &StateSpec{Path: "notes.txt", Contains: "done"}
		},
		"place":        func(it *Item) { it.Effect = "ref:main" },
		"quoted words": func(it *Item) { it.From = oneAsk },
		"proof":        func(it *Item) { it.Change = true },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.frozen("r1", "x", oneAsk, base, Item{ID: "c", Statement: "I read it", From: oneAsk, Method: MethodConfirm})
			if err := w.svc.NoteHolder("r1", "w1"); err != nil {
				t.Fatal(err)
			}
			stronger := base
			change(&stronger)
			l := must[*List](t)(w.svc.Edit(context.Background(), EditInput{RequestID: "r1", Upsert: []Item{stronger}, Words: "stronger"}, worker))
			why, _ := changesPending(l, l.ChangesSinceFirst())
			if why == "" {
				t.Fatalf("a stronger check passed without review: %+v", l.ChangesSinceFirst())
			}
		})
	}
}
