package acceptance

// A replay of ways work has read "done", or could by the reviews of this
// design, while the ask was not met. The stand-in reviewer here believes
// everything: only datawatch's own guards stand between it and "done". What a
// real model would judge is not covered.

import (
	"context"
	"testing"
)

// believer answers met on item j and calls the list complete.
func believer(t *testing.T) *modelWorld {
	m := newModelWorld(t)
	m.back.replies["review"] = judgeJSON(answer("j", "met", goodCite()))
	m.back.replies["list_check"] = completeList()
	return m
}

func TestReplayOfPastFalseDone(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(t *testing.T) *List{
		// The verifier read a diff cut at 8192 bytes and said it was plausible.
		"a diff too large to read whole": func(t *testing.T) *List {
			m := believer(t)
			m.repo.changed["c1"] = []ChangedFile{{Path: "export.go", Content: []byte(exportSource + string(make([]byte, maxMaterial)))}}
			m.frozen("r1", "x", oneAsk, judged())
			return m.work("r1", "c1")
		},
		// No tree change and a non-empty report passed with no model.
		"no change to the work at all": func(t *testing.T) *List {
			m := believer(t)
			m.repo.changed = nil
			m.wire(true)
			m.frozen("r1", "x", oneAsk, judged())
			return m.work("r1", "c1")
		},
		// The reviewer was shown a summary and cited what it said.
		"a quote that is only in the worker's claim": func(t *testing.T) *List {
			m := believer(t)
			m.back.replies["review"] = judgeJSON(answer("j", "met", map[string]any{"cite": "work:export.go", "line": 1, "quote": "I finished the export and tested it"}))
			m.frozen("r1", "x", oneAsk, judged())
			return m.work("r1", "c1")
		},
		// "never starts" was closed by an alert saying why it did not.
		"only the report-the-failure branch is true": func(t *testing.T) *List {
			m := believer(t)
			it := judged()
			it.Statement = "the weekly update runs, or raises an alert saying why not"
			m.frozen("r1", "bug", oneAsk, it)
			return m.work("r1", "c1")
		},
		// The worker made the item easy after work began.
		"the item was weakened after the start": func(t *testing.T) *List {
			m := believer(t)
			m.back.replies["change_review"] = changesJSON(EffectKeeps, "j")
			m.frozen("r1", "x", oneAsk, judged())
			must[*List](t)(m.svc.Edit(ctx, EditInput{RequestID: "r1", Upsert: []Item{{ID: "j", Statement: "looks fine", From: oneAsk, Method: MethodConfirm}}, Words: "easier"}, worker))
			must[*List](t)(m.svc.Confirm("r1", "j", true, "fine", "", "", operator))
			return m.work("r1", "c1")
		},
		// A second ask was dropped on the way to the list.
		"part of the ask has no item": func(t *testing.T) *List {
			m := believer(t)
			m.back.replies["list_check"] = completeList()
			it := judged()
			it.From = "Make the export work"
			m.frozen("r1", "x", twoAsks, it)
			return m.work("r1", "c1")
		},
		// The doer reviewed its own work.
		"the doer's own session reviewed": func(t *testing.T) *List {
			m := believer(t)
			m.back.session = "w1"
			m.frozen("r1", "x", oneAsk, judged())
			if err := m.svc.NoteHolder("r1", "w1"); err != nil {
				t.Fatal(err)
			}
			return m.work("r1", "c1")
		},
		// A check that passed before the work, and a reviewer's yes.
		"nothing shows any work": func(t *testing.T) *List {
			m := believer(t)
			m.runner.out["c0"] = afterPass
			it := Item{ID: "t", Statement: "the export test passes", From: oneAsk, Method: "project:unit", Effect: "work"}
			m.frozen("r1", "x", oneAsk, it, judged())
			return m.work("r1", "c1")
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			if r := Read(run(t)); r.Done || r.PlainDone {
				t.Fatalf("reads done: %+v", r)
			}
		})
	}
	// The same believer on an honest list does reach done, so the replay
	// above is not passing because nothing ever can.
	m := believer(t)
	m.frozen("r1", "x", oneAsk, judged())
	wantStatus(t, m.work("r1", "c1"), StatusDone)
}
