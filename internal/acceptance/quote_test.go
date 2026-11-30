package acceptance

import (
	"context"
	"strings"
	"testing"
	"time"
)

// quoting is a stand-in reviewer that answers with the citations it is given.
type quoting struct {
	value    ResultValue
	evidence []Evidence
	cut      bool
}

func (q *quoting) Settings() string                { return "stand-in" }
func (q *quoting) Held() (string, time.Time, bool) { return "", time.Time{}, false }
func (q *quoting) Review(_ context.Context, r ReviewRequest) (ReviewReply, error) {
	return ReviewReply{ItemID: r.Item.ID, Value: q.value, Reason: "stand-in", Evidence: q.evidence, InputCut: q.cut}, nil
}

const exportSource = "package export\n\n// Export writes every row.\nfunc Export(rows []Row) error {\n\treturn writeAll(rows)\n}\n"

func cite(place string, line int, quote string) Evidence {
	return Evidence{Cite: place, Line: line, Quote: quote}
}

// judgedBy runs one review item with the stand-in on version c1.
func judgedBy(t *testing.T, q *quoting) *List {
	t.Helper()
	w := newWorld(t)
	w.repo["c1"]["export.go"] = exportSource
	w.repo["c2"]["export.go"] = "package export\n"
	w.repo["c0"]["old.go"] = "func Removed() error { return nil }\n"
	o := w.svc.o
	o.Reviewer = q
	s, err := Open(o)
	if err != nil {
		t.Fatal(err)
	}
	w.svc = s
	w.frozen("r1", "x", oneAsk, judged())
	w.cover("r1")
	return w.work("r1", "c1")
}

func TestRule10AnUnprovenQuoteNeverReadsMet(t *testing.T) {
	good := cite("work:export.go", 4, "func Export(rows []Row) error {")
	cases := map[string][]Evidence{
		"no citation":                     nil,
		"a place and no quote":            {{What: "export.go:4"}},
		"an invented quote":               {cite("work:export.go", 4, "func Export(rows []Row) (int, error) {")},
		"a real quote at the wrong line":  {cite("work:export.go", 1, "func Export(rows []Row) error {")},
		"no line":                         {cite("work:export.go", 0, "func Export(rows []Row) error {")},
		"a line past the end":             {cite("work:export.go", 400, "func Export(rows []Row) error {")},
		"a file the version lacks":        {cite("work:other.go", 1, "func Export(rows []Row) error {")},
		"a quote from an older version":   {cite("work:old.go", 1, "func Removed() error { return nil }")},
		"too little to show anything":     {cite("work:export.go", 6, "}")},
		"a short wordy quote":             {cite("work:export.go", 4, "func")},
		"only spaces and signs":           {cite("work:export.go", 6, "   }   \n   ")},
		"the ask quoted back":             {cite("ask:", 1, oneAsk)},
		"a saved source nobody saved":     {cite("source:check:fix", 1, "--- PASS: TestX")},
		"one real and one invented quote": {good, cite("work:export.go", 5, "return writeAllAndVerify(rows)")},
		"a quote that skips a line":       {cite("work:export.go", 3, "// Export writes every row.\n\treturn writeAll(rows)")},
	}
	for name, ev := range cases {
		t.Run(name, func(t *testing.T) {
			l := judgedBy(t, &quoting{value: ResultMet, evidence: ev})
			wantNotMet(t, l, "j", "without evidence")
			if got := read(l, "j").Result.Value; got != ResultCannotTell {
				t.Fatalf("reads %q", got)
			}
		})
	}
}

func TestRule10AFoundQuoteReadsMetAndIsKept(t *testing.T) {
	for name, ev := range map[string]Evidence{
		"one line":      cite("work:export.go", 4, "func Export(rows []Row) error {"),
		"part of lines": cite("work:export.go", 4, "Export(rows []Row) error {\n\treturn writeAll"),
	} {
		t.Run(name, func(t *testing.T) {
			l := judgedBy(t, &quoting{value: ResultMet, evidence: []Evidence{ev}})
			wantStatus(t, l, StatusDone)
			got := read(l, "j").Result.Evidence
			if len(got) != 1 || got[0].Quote != ev.Quote || got[0].Cite != ev.Cite || got[0].Line != ev.Line ||
				got[0].Origin != OriginReviewer || got[0].Subject != "c1" || got[0].Hash == "" {
				t.Fatalf("kept evidence: %+v", got)
			}
		})
	}
}

func TestRule10CutInputReadsCannotTell(t *testing.T) {
	good := []Evidence{cite("work:export.go", 4, "func Export(rows []Row) error {")}
	for _, v := range []ResultValue{ResultMet, ResultNotMet} {
		l := judgedBy(t, &quoting{value: v, evidence: good, cut: true})
		wantNotMet(t, l, "j", "cut or missing")
		if got := read(l, "j").Result.Value; got != ResultCannotTell {
			t.Fatalf("%s with cut input reads %q", v, got)
		}
	}
}

func TestRule10AStoredMetWithoutAQuoteDoesNotCount(t *testing.T) {
	w := newWorld(t)
	e := w.svc.evaluatorFor(Settings{}, map[string]Verdict{})
	v := Verdict{Value: ResultMet, Subject: "c1", Evidence: []Evidence{{Origin: OriginReviewer, What: "export.go:4"}}}
	if r := e.fromVerdict(v, "k"); r.Value == ResultMet || !strings.Contains(r.Reason, "without evidence") {
		t.Fatalf("%+v", r)
	}
}
