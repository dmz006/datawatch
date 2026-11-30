package acceptance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

// standIn is the stand-in model: a ReviewBackend that answers from the test.
type standIn struct {
	calls   []ModelRequest
	replies map[string]string // by purpose
	err     error
	cut     bool
	held    time.Time
	// what the run reports about itself
	model, session, parent string
	noRunID, noModel       bool
	// allMet answers met, with a good quote, for exactly the items asked.
	allMet bool
}

var askedItem = regexp.MustCompile(`(?m)^ITEM (\S+)$`)

func (s *standIn) Held() (string, time.Time, bool) { return "usage", s.held, !s.held.IsZero() }

func (s *standIn) Run(_ context.Context, req ModelRequest) (ModelAnswer, error) {
	s.calls = append(s.calls, req)
	if s.err != nil {
		return ModelAnswer{}, s.err
	}
	a := ModelAnswer{RunID: fmt.Sprintf("run-%d", len(s.calls)), SessionID: s.session, ParentSessionID: s.parent, Model: req.Model, Text: s.replies[req.Purpose], InputCut: s.cut}
	if s.allMet && req.Purpose == "review" {
		var answers []map[string]any
		for _, m := range askedItem.FindAllStringSubmatch(req.Prompt, -1) {
			answers = append(answers, answer(m[1], "met", goodCite()))
		}
		a.Text = judgeJSON(answers...)
	}
	if s.model != "" {
		a.Model = s.model
	}
	if s.noModel {
		a.Model = ""
	}
	if s.noRunID {
		a.RunID = ""
	}
	return a, nil
}

func (s *standIn) count(purpose string) int {
	n := 0
	for _, c := range s.calls {
		if c.Purpose == purpose {
			n++
		}
	}
	return n
}

// diffRepo is a fake repository that can also say what changed.
type diffRepo struct {
	fakeRepo
	changed map[string][]ChangedFile // by the version judged
	err     error
}

func (d diffRepo) Changes(_ context.Context, _, to Subject, _ int) ([]ChangedFile, string, error) {
	if d.err != nil {
		return nil, "", d.err
	}
	var diff strings.Builder
	for _, f := range d.changed[to.Commit] {
		diff.WriteString("+++ " + f.Path + "\n+" + string(f.Content))
	}
	return d.changed[to.Commit], diff.String(), nil
}

type modelWorld struct {
	*world
	model *string
	back  *standIn
	repo  diffRepo
}

// newModelWorld wires the real model reviewer and drafter over the stand-in.
func newModelWorld(t *testing.T) *modelWorld {
	t.Helper()
	w := newWorld(t)
	w.repo["c1"]["export.go"] = exportSource
	changed := []ChangedFile{{Path: "export.go", Content: []byte(exportSource)}}
	model := "haiku"
	m := &modelWorld{world: w, model: &model, back: &standIn{replies: map[string]string{}},
		repo: diffRepo{fakeRepo: w.repo, changed: map[string][]ChangedFile{"c1": changed, "c2": changed}}}
	m.wire(true)
	return m
}

func (m *modelWorld) wire(withReviewer bool) {
	m.t.Helper()
	o := m.svc.o
	o.Repo, o.Reviewer, o.Drafter = m.repo, nil, nil
	if withReviewer {
		r := NewModelReviewer(m.back, func() string { return *m.model })
		o.Reviewer, o.Drafter = r, r
	}
	s, err := Open(o)
	if err != nil {
		m.t.Fatal(err)
	}
	m.svc = s
}

func goodCite() map[string]any {
	return map[string]any{"cite": "work:export.go", "line": 4, "quote": "func Export(rows []Row) error {"}
}

func answer(id, result string, cites ...map[string]any) map[string]any {
	return map[string]any{"id": id, "result": result, "reason": "stand-in", "citations": cites}
}

func asJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func judgeJSON(answers ...map[string]any) string { return asJSON(map[string]any{"items": answers}) }

func judged2() Item {
	return Item{ID: "k", Statement: "the export is called", From: oneAsk, Method: MethodReview}
}

func bothMet() string {
	return judgeJSON(answer("j", "met", goodCite()), answer("k", "met", goodCite()))
}

func TestOneRunJudgesEveryItemOfARequest(t *testing.T) {
	m := newModelWorld(t)
	m.back.replies["review"] = bothMet()
	m.frozen("r1", "x", oneAsk, judged(), judged2())
	m.cover("r1")
	l := m.work("r1", "c1")
	wantStatus(t, l, StatusDone)
	m.work("r1", "c1")
	if m.back.count("review") != 1 || len(m.back.calls) != 1 {
		t.Fatalf("calls: %+v", m.back.calls)
	}
	p := m.back.calls[0].Prompt
	for _, want := range []string{oneAsk, "the report answers the question", "the export is called", "work:export.go", "4| func Export(rows []Row) error {", "source:diff"} {
		if !strings.Contains(p, want) {
			t.Errorf("the reviewer was not shown %q", want)
		}
	}
	if m.back.calls[0].Model != "haiku" {
		t.Fatalf("model %q", m.back.calls[0].Model)
	}
	if run := l.State["j"].Result.RunKey; run == "" || len(m.svc.data.Verdicts) != 2 {
		t.Fatalf("verdicts %+v", m.svc.data.Verdicts)
	}
}

func TestADatawatchSavedSourceCanBeQuoted(t *testing.T) {
	m := newModelWorld(t)
	m.back.replies["review"] = judgeJSON(answer("j", "met", map[string]any{"cite": "source:diff", "line": 1, "quote": "+++ export.go"}))
	m.frozen("r1", "x", oneAsk, judged())
	m.cover("r1")
	wantStatus(t, m.work("r1", "c1"), StatusDone)
}

func TestAnIncompleteOrBrokenReplyGivesNoMet(t *testing.T) {
	extra := judgeJSON(answer("j", "met", goodCite()), answer("k", "met", goodCite()), answer("zz", "met", goodCite()))
	for name, reply := range map[string]string{
		"an item is missing":   judgeJSON(answer("j", "met", goodCite())),
		"an unknown item":      extra,
		"an item twice":        judgeJSON(answer("j", "met", goodCite()), answer("j", "met", goodCite())),
		"an unknown result":    judgeJSON(answer("j", "met", goodCite()), answer("k", "great", goodCite())),
		"not JSON":             "all items are met",
		"text after the reply": bothMet() + "\nand everything is done",
		"empty":                "",
	} {
		t.Run(name, func(t *testing.T) {
			m := newModelWorld(t)
			m.back.replies["review"] = reply
			m.frozen("r1", "x", oneAsk, judged(), judged2())
			m.cover("r1")
			for range 6 {
				l := m.work("r1", "c1")
				wantNotMet(t, l, "j", "")
				wantNotMet(t, l, "k", "")
				if got := read(l, "j").Result.Value; got != ResultCannotTell {
					t.Fatalf("reads %q", got)
				}
			}
			if m.back.count("review") != 3 { // the first run and two retries
				t.Fatalf("calls = %d", m.back.count("review"))
			}
		})
	}
}

func TestAReviewerTimeoutReadsCannotTell(t *testing.T) {
	m := newModelWorld(t)
	m.back.err = errors.New("context deadline exceeded")
	m.frozen("r1", "x", oneAsk, judged())
	wantNotMet(t, m.work("r1", "c1"), "j", "failed")
}

func TestAMetWithoutAFoundQuoteInARunIsNotMet(t *testing.T) {
	m := newModelWorld(t)
	m.back.replies["review"] = judgeJSON(answer("j", "met", map[string]any{"cite": "work:export.go", "line": 4, "quote": "func Import() error {"}), answer("k", "met", goodCite()))
	m.frozen("r1", "x", oneAsk, judged(), judged2())
	m.cover("r1")
	l := m.work("r1", "c1")
	wantNotMet(t, l, "j", "without evidence")
	if read(l, "k").Result.Value != ResultMet {
		t.Fatalf("%+v", read(l, "k"))
	}
	m.work("r1", "c1")
	if m.back.count("review") != 1 {
		t.Fatalf("an invented quote bought another run: %d", m.back.count("review"))
	}
}

func TestTheReviewerIsNeverADoer(t *testing.T) {
	for name, setup := range map[string]func(m *modelWorld){
		"the holder":         func(m *modelWorld) { m.back.session = "w1" },
		"the holder's child": func(m *modelWorld) { m.back.session, m.back.parent = "kid", "w1" },
		"a former holder": func(m *modelWorld) {
			must[*List](m.t)(m.svc.NoteUnitReplaced("r1", "reset", "r1b", operator))
			m.back.session = "w1"
		},
		"a session that changed the list": func(m *modelWorld) {
			must[*List](m.t)(m.svc.Edit(context.Background(), EditInput{RequestID: "r1", Upsert: []Item{judged2()}, Words: "add"}, shadow))
			m.back.session = "s9"
			m.back.replies["review"] = bothMet()
		},
		"a run with no id": func(m *modelWorld) { m.back.noRunID = true },
	} {
		t.Run(name, func(t *testing.T) {
			m := newModelWorld(t)
			m.back.replies["review"] = judgeJSON(answer("j", "met", goodCite()))
			m.frozen("r1", "x", oneAsk, judged())
			if err := m.svc.NoteHolder("r1", "w1"); err != nil {
				t.Fatal(err)
			}
			setup(m)
			l := m.work("r1", "c1")
			wantNotMet(t, l, "j", "")
			if r := read(l, "j").Result; !strings.Contains(r.Reason, "not independent") && !strings.Contains(r.Reason, "no id") {
				t.Fatalf("reason %q", r.Reason)
			}
		})
	}
}

func TestAStoredVerdictDoesNotCountForARequestTheReviewerWorkedOn(t *testing.T) {
	m := newModelWorld(t)
	m.back.session = "s1"
	m.back.replies["review"] = judgeJSON(answer("j", "met", goodCite()))
	m.frozen("r1", "x", oneAsk, judged())
	wantMet := m.work("r1", "c1")
	if read(wantMet, "j").Result.Value != ResultMet {
		t.Fatalf("%+v", read(wantMet, "j"))
	}
	m.frozen("r2", "x", oneAsk, judged())
	if err := m.svc.NoteHolder("r2", "s1"); err != nil {
		t.Fatal(err)
	}
	wantNotMet(t, m.work("r2", "c1"), "j", "not independent")
}

func TestOnlySonnetOrHaikuNeverOpus(t *testing.T) {
	for _, ok := range []string{"haiku", "sonnet", "Sonnet", "claude-sonnet-5-5", "claude-haiku-4-5-20251001", "claude-3-5-haiku-20241022", "claude-3-5-sonnet-latest"} {
		if err := ValidateReviewerModel(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "opus", "claude-opus-5-5", "claude-fable-5-2", "sonnet-opus", "opus-sonnet", "claude-sonnet-opus", "gpt-5", "qwen3:27b", "haiku opus", "claude-sonnet-5-5,claude-opus-5-5", "best"} {
		if ValidateReviewerModel(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestADisallowedOrWrongModelNeverGivesAMet(t *testing.T) {
	cases := map[string]struct {
		setting string
		setup   func(*standIn)
		calls   int
	}{
		"no model set":               {"", func(*standIn) {}, 0},
		"opus set":                   {"claude-opus-5-5", func(*standIn) {}, 0},
		"the run used opus":          {"sonnet", func(s *standIn) { s.model = "claude-opus-5-5" }, 1},
		"the run used another model": {"sonnet", func(s *standIn) { s.model = "claude-haiku-5-5" }, 1},
		"the run names no model":     {"sonnet", func(s *standIn) { s.noModel = true }, 1},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			m := newModelWorld(t)
			*m.model = c.setting
			c.setup(m.back)
			m.back.replies["review"] = judgeJSON(answer("j", "met", goodCite()))
			m.frozen("r1", "x", oneAsk, judged())
			m.cover("r1")
			l := m.work("r1", "c1")
			wantNotMet(t, l, "j", "")
			if m.back.count("review") != c.calls {
				t.Fatalf("calls = %d, want %d (%s)", m.back.count("review"), c.calls, read(l, "j").Result.Reason)
			}
		})
	}
}

func TestCutOrMissingMaterialStartsNoRun(t *testing.T) {
	for name, setup := range map[string]func(m *modelWorld){
		"the change cannot be read": func(m *modelWorld) { m.repo.err = errors.New("binary file"); m.wire(true) },
		"nothing changed":           func(m *modelWorld) { m.repo.changed = nil; m.wire(true) },
		"too large": func(m *modelWorld) {
			m.repo.changed["c1"] = []ChangedFile{{Path: "big.txt", Content: []byte(strings.Repeat("a line of the work\n", 20000))}}
		},
		"the repository cannot list changes": func(m *modelWorld) {
			o := m.svc.o
			o.Repo = m.repo.fakeRepo
			s, err := Open(o)
			if err != nil {
				m.t.Fatal(err)
			}
			m.svc = s
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := newModelWorld(t)
			setup(m)
			m.back.replies["review"] = judgeJSON(answer("j", "met", goodCite()))
			m.frozen("r1", "x", oneAsk, judged())
			m.cover("r1")
			wantNotMet(t, m.work("r1", "c1"), "j", "cut or missing")
			if len(m.back.calls) != 0 {
				t.Fatalf("calls: %d", len(m.back.calls))
			}
		})
	}
	t.Run("the start version is unknown", func(t *testing.T) {
		m := newModelWorld(t)
		delete(m.res.at, "")
		m.back.replies["review"] = judgeJSON(answer("j", "met", goodCite()))
		m.frozen("r1", "x", oneAsk, judged())
		m.cover("r1")
		wantNotMet(t, m.work("r1", "c1"), "j", "cut or missing")
		if len(m.back.calls) != 0 {
			t.Fatalf("calls: %d", len(m.back.calls))
		}
	})
	t.Run("the run says its input was cut", func(t *testing.T) {
		m := newModelWorld(t)
		m.back.cut = true
		m.back.replies["review"] = judgeJSON(answer("j", "met", goodCite()))
		m.frozen("r1", "x", oneAsk, judged())
		m.cover("r1")
		wantNotMet(t, m.work("r1", "c1"), "j", "cut or missing")
	})
}

func TestAUsageHoldStartsNoReviewerRun(t *testing.T) {
	m := newModelWorld(t)
	m.back.held = m.now.Add(time.Hour)
	m.frozen("r1", "x", oneAsk, judged())
	m.cover("r1")
	wantStatus(t, m.work("r1", "c1"), StatusWaiting)
	if len(m.back.calls) != 0 {
		t.Fatalf("calls: %d", len(m.back.calls))
	}
}

func TestAnItemNeedingAReviewerStaysNotDoneWithoutOne(t *testing.T) {
	m := newModelWorld(t)
	m.back.replies["review"] = judgeJSON(answer("j", "met", goodCite()))
	open := Item{ID: "c", Statement: "seen", From: oneAsk, Method: MethodConfirm}
	m.frozen("r1", "x", oneAsk, judged(), open)
	m.cover("r1")
	if read(m.work("r1", "c1"), "j").Result.Value != ResultMet {
		t.Fatal("setup")
	}
	// The reviewer goes away and the work moves on.
	m.wire(false)
	l := m.work("r1", "c2")
	wantNotMet(t, l, "j", "no reviewer")
	l = must[*List](t)(m.svc.Confirm("r1", "c", true, "seen", "", "", operator))
	if Read(l).Done {
		t.Fatalf("%+v", Read(l))
	}
	wantNotMet(t, m.work("r1", "c2"), "j", "no reviewer")
}

func TestAWorkerSayingItIsDoneNeverMarksItDone(t *testing.T) {
	m := newModelWorld(t)
	m.wire(false)
	m.frozen("r1", "x", oneAsk, judged(), Item{ID: "c", Statement: "seen", From: oneAsk, Method: MethodConfirm})
	if err := m.svc.NoteHolder("r1", "w1"); err != nil {
		t.Fatal(err)
	}
	if err := m.svc.NoteClaimedDone("r1"); err != nil {
		t.Fatal(err)
	}
	hash := must[*List](t)(m.svc.Get("r1")).Hash()
	must[*List](t)(m.svc.Confirm("r1", "c", true, "I did it", "", "", worker))
	must[*List](t)(m.svc.Confirm("r1", coverageItem, true, "covers", "", hash, worker))
	must[*List](t)(m.svc.Accept("r1", "j", "trust me", "done", "", worker))
	l := m.work("r1", "c1")
	r := Read(l)
	if r.Done || r.PlainDone || !r.FinishedNotAccepted || r.Label != "finished, not accepted" {
		t.Fatalf("%+v", r)
	}
	if ov := must[Overview](t)(m.svc.Overview()); ov.Lists[0].Label != "finished, not accepted" || ov.Lists[0].Done {
		t.Fatalf("%+v", ov.Lists)
	}
}

func TestADoneListDoesNotReadFinishedNotAccepted(t *testing.T) {
	m := newModelWorld(t)
	m.back.replies["review"] = judgeJSON(answer("j", "met", goodCite()))
	m.frozen("r1", "x", oneAsk, judged())
	m.cover("r1")
	m.work("r1", "c1")
	if err := m.svc.NoteClaimedDone("r1"); err != nil {
		t.Fatal(err)
	}
	if r := Read(must[*List](t)(m.svc.Get("r1"))); !r.Done || r.FinishedNotAccepted || r.Label != "done" {
		t.Fatalf("%+v", r)
	}
}
