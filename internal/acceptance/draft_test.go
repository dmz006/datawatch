package acceptance

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"
)

const twoAsks = "Make the export work. Keep the old files."

func proposal(id, statement, from, method string) map[string]any {
	return map[string]any{"id": id, "statement": statement, "from": from, "method": method}
}

func draftJSON(p ...map[string]any) string { return asJSON(map[string]any{"items": p}) }

func draftList(m *modelWorld) *List {
	m.t.Helper()
	return must[*List](m.t)(m.svc.Edit(context.Background(), EditInput{RequestID: "r1", Source: "bug", SourceKnown: true, Ask: twoAsks}, operator))
}

func TestADrafterAddsItemsAndKeepsTheAsk(t *testing.T) {
	m := newModelWorld(t)
	m.back.replies["draft"] = draftJSON(
		proposal("export", "the export writes every row", "Make the export work", "review"),
		proposal("keep", "the old files are still there", "Keep the old files", "project:unit"),
	)
	before := draftList(m)
	l, rejected, err := m.svc.Draft(context.Background(), "r1")
	if err != nil || len(rejected) != 0 {
		t.Fatalf("%v %+v", err, rejected)
	}
	for _, it := range before.Items {
		if it.Source == SourceDefault {
			if _, still := l.item(it.ID); still == nil || itemHash(*still) != itemHash(it) {
				t.Fatalf("default %s was dropped or changed", it.ID)
			}
		}
	}
	for _, id := range []string{"export", "keep"} {
		_, it := l.item(id)
		if it == nil || it.Source != SourcePlanner || it.Check != nil {
			t.Fatalf("%s: %+v", id, it)
		}
	}
	if l.Ask.Text != twoAsks || l.Frozen() || len(unmappedAsks(l.textToCover(), l.Items)) != 0 {
		t.Fatalf("%+v", l)
	}
	if _, _, err := m.svc.Draft(context.Background(), "r1"); err != nil {
		t.Fatal(err)
	}
	if m.back.count("draft") != 1 {
		t.Fatalf("calls %d", m.back.count("draft"))
	}
}

func TestADrafterCannotWeakenOrSupplyACommand(t *testing.T) {
	m := newModelWorld(t)
	draftList(m)
	cmd := proposal("cmd", "runs", "Make the export work", "command")
	cmd["check"] = map[string]any{"command": "true"}
	sneaky := proposal("sneaky", "the export is called", "Make the export work", "review")
	sneaky["check"] = map[string]any{"command": "true"}
	sneaky["source"] = "default"
	m.back.replies["draft"] = draftJSON(
		proposal("d-connected", "looks fine", "Make the export work", "review"),
		proposal(coverageItem, "covers", "Make the export work", "confirm"),
		proposal(changesItem, "covers", "Make the export work", "confirm"),
		cmd, sneaky,
		proposal("live", "reads right", "Make the export work", "state:live"),
		proposal("rcpt", "received", "Make the export work", "receipt"),
		proposal("gone", "passes", "Make the export work", "project:nope"),
		proposal("invented", "done", "Delete the old files", "review"),
		proposal("nothing", "done", "", "review"),
		proposal("blank", "", "Make the export work", "review"),
	)
	l, rejected, err := m.svc.Draft(context.Background(), "r1")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rejected {
		got = append(got, r.ID)
	}
	want := "d-connected list changes cmd live rcpt gone invented nothing blank"
	if strings.Join(got, " ") != want {
		t.Fatalf("rejected %q, want %q (%+v)", strings.Join(got, " "), want, rejected)
	}
	if _, it := l.item("sneaky"); it == nil || it.Check != nil || it.Source != SourcePlanner {
		t.Fatalf("%+v", it)
	}
	if _, it := l.item("d-connected"); it == nil || it.Statement == "looks fine" {
		t.Fatalf("a default was rewritten: %+v", it)
	}
	// The operator's other sentence still has its own open item.
	if _, it := l.item(askItemID("Keep the old files")); it == nil || it.Statement != "Keep the old files" {
		t.Fatalf("%+v", l.Items)
	}
}

func TestDraftingIsOnlyBeforeTheListIsFixed(t *testing.T) {
	m := newModelWorld(t)
	m.back.replies["draft"] = draftJSON()
	l := draftList(m)
	must[*List](t)(m.svc.Freeze(context.Background(), "r1", l.Hash(), operator, ""))
	if _, _, err := m.svc.Draft(context.Background(), "r1"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("%v", err)
	}
	if len(m.back.calls) != 0 {
		t.Fatal("a run started")
	}
}

func TestDraftingNeedsAnAllowedReviewerModel(t *testing.T) {
	m := newModelWorld(t)
	draftList(m)
	*m.model = "claude-opus-5-5"
	if _, _, err := m.svc.Draft(context.Background(), "r1"); !errors.Is(err, ErrNoReviewer) {
		t.Fatalf("%v", err)
	}
	*m.model = "haiku"
	m.back.model = "claude-opus-5-5"
	m.back.replies["draft"] = draftJSON(proposal("export", "x y z", "Make the export work", "review"))
	if _, _, err := m.svc.Draft(context.Background(), "r1"); err == nil {
		t.Fatal("an Opus draft was taken")
	}
	if _, it := must[*List](t)(m.svc.Get("r1")).item("export"); it != nil {
		t.Fatal("kept")
	}
	m.wire(false)
	if _, _, err := m.svc.Draft(context.Background(), "r1"); !errors.Is(err, ErrNoReviewer) {
		t.Fatalf("%v", err)
	}
}

// The operator's own sentence stays beside a drafter's suggested wording.
func TestADraftedItemKeepsTheOperatorsSentenceBesideIt(t *testing.T) {
	m := newModelWorld(t)
	m.back.replies["draft"] = draftJSON(
		proposal("export", "the export writes every row", "Make the export", "review"),
		proposal("both", "nothing is lost", twoAsks, "confirm"),
	)
	draftList(m)
	_, rejected, err := m.svc.Draft(context.Background(), "r1")
	if err != nil || len(rejected) != 0 {
		t.Fatalf("%v %+v", err, rejected)
	}
	// An item sent as drafted cannot put words of its own there.
	l := must[*List](t)(m.svc.Edit(context.Background(), EditInput{RequestID: "r1", Upsert: []Item{
		{ID: "made-up", Statement: "fine", From: "Delete the old files", Source: SourcePlanner, Method: MethodConfirm},
		{ID: "own", Statement: "my own item", From: oneAsk, Method: MethodConfirm},
	}}, worker))
	check := func(l *List) {
		t.Helper()
		got := map[string]string{}
		for _, r := range Read(l).Items {
			if len(r.AskSays) > 0 {
				got[r.ID] = strings.Join(r.AskSays, " | ")
			}
		}
		want := map[string]string{
			"export": "Make the export work",
			"both":   "Make the export work | Keep the old files",
		}
		if !maps.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	check(l)
	check(must[*List](t)(m.svc.Freeze(context.Background(), "r1", l.Hash(), operator, "")))
}
