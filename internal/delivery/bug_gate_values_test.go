package delivery

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

type bugGateCtxKey struct{}

type bugGateRecorder struct {
	calls   []string
	args    []any
	verdict Verdict
	rework  bool
	err     error
}

func (f *bugGateRecorder) note(ctx context.Context, name string, args ...any) {
	f.calls = append(f.calls, name)
	f.args = append([]any{ctx.Value(bugGateCtxKey{})}, args...)
}

func (f *bugGateRecorder) Prepare(ctx context.Context, r Request, content RequestContent) error {
	f.note(ctx, "Prepare", r, content)
	return f.err
}

func (f *bugGateRecorder) Holder(ctx context.Context, requestID, sessionID string) error {
	f.note(ctx, "Holder", requestID, sessionID)
	return f.err
}

func (f *bugGateRecorder) Started(ctx context.Context, requestID string, kind RequestKind) error {
	f.note(ctx, "Started", requestID, kind)
	return f.err
}

func (f *bugGateRecorder) Check(ctx context.Context, r Request) (Verdict, error) {
	f.note(ctx, "Check", r)
	return f.verdict, f.err
}

func (f *bugGateRecorder) Rework(ctx context.Context, r Request) (bool, error) {
	f.note(ctx, "Rework", r)
	return f.rework, f.err
}

func (f *bugGateRecorder) Waive(ctx context.Context, c Caller, r Request, in ReasonInput) (Verdict, error) {
	f.note(ctx, "Waive", c, r, in)
	return f.verdict, f.err
}

func bugGateRequest(kind RequestKind) Request {
	return Request{ID: "r-31", Kind: kind, Role: "r-role", Scope: Scope{Kind: "project", ID: "p-31"},
		Source: SourceRef{Type: "bug", ID: "rec-31"}, KeyHash: "h-31", Creator: "datawatch", After: "r-30"}
}

func bugGateCaller() Caller {
	return Caller{Kind: "session", SessionID: "host-31ab", Peer: "peer-31", Surface: "mcp", ClaimedName: "someone", ClaimedSession: "host-99ff"}
}

func bugGateReason() ReasonInput {
	return ReasonInput{ReasonCode: "cannot_prove", Words: "the operator's own words", RepeatOK: true}
}

func bugGateCtx() context.Context {
	return context.WithValue(context.Background(), bugGateCtxKey{}, "mine")
}

func TestSrcBugGatePassesTheOtherCallsStraightThrough(t *testing.T) {
	boom := errors.New("boom")
	f := &bugGateRecorder{err: boom, rework: true}
	g := NewBugGate(f, func(Request) (bool, error) {
		t.Fatal("onMain asked")
		return false, nil
	})
	content := RequestContent{Ask: "a", ProjectDir: "/d"}
	req := bugGateRequest("bug")
	expect := func(args ...any) {
		t.Helper()
		want := append([]any{"mine"}, args...)
		if !reflect.DeepEqual(f.args, want) {
			t.Fatalf("inner got %#v, want %#v", f.args, want)
		}
	}
	if err := g.Prepare(bugGateCtx(), req, content); err != boom {
		t.Fatalf("Prepare error = %v", err)
	}
	expect(req, content)
	if err := g.Holder(bugGateCtx(), "r-31", "s-31"); err != boom {
		t.Fatalf("Holder error = %v", err)
	}
	expect("r-31", "s-31")
	if err := g.Started(bugGateCtx(), "r-31", "bug"); err != boom {
		t.Fatalf("Started error = %v", err)
	}
	expect("r-31", RequestKind("bug"))
	if ok, err := g.Rework(bugGateCtx(), req); !ok || err != boom {
		t.Fatalf("Rework = %v %v", ok, err)
	}
	expect(req)
	if want := "Prepare,Holder,Started,Rework"; strings.Join(f.calls, ",") != want {
		t.Fatalf("calls = %v, want %s", f.calls, want)
	}
}

func TestSrcBugGateGivesTheInnerListAndOnMainTheSameCall(t *testing.T) {
	for _, call := range []string{"Check", "Waive"} {
		t.Run(call, func(t *testing.T) {
			f := &bugGateRecorder{verdict: Verdict{Closes: true}}
			var asked []Request
			g := NewBugGate(f, func(r Request) (bool, error) {
				asked = append(asked, r)
				return true, nil
			})
			req := bugGateRequest("bug")
			want := []any{"mine", req}
			var err error
			if call == "Check" {
				_, err = g.Check(bugGateCtx(), req)
			} else {
				want = []any{"mine", bugGateCaller(), req, bugGateReason()}
				_, err = g.Waive(bugGateCtx(), bugGateCaller(), req, bugGateReason())
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(f.calls, []string{call}) || !reflect.DeepEqual(f.args, want) {
				t.Fatalf("inner got %v %#v, want %s %#v", f.calls, f.args, call, want)
			}
			if !reflect.DeepEqual(asked, []Request{req}) {
				t.Fatalf("onMain asked about %#v, want %#v", asked, req)
			}
		})
	}
}

func TestSrcBugGateChangesOnlyClosesAndReason(t *testing.T) {
	at := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	closing := Verdict{At: at, Status: "verified", Closes: true, NotMet: true, Reason: "inner_code"}
	open := Verdict{At: at, Status: "open", Reason: "inner_code"}
	held := Verdict{At: at, Status: "verified", NotMet: true, Reason: "bug_not_on_main"}
	yes := func(Request) (bool, error) { return true, nil }
	no := func(Request) (bool, error) { return false, nil }
	cannot := func(Request) (bool, error) { return true, errors.New("cannot tell") }
	cannotNo := func(Request) (bool, error) { return false, errors.New("cannot tell") }
	never := func(Request) (bool, error) {
		t.Error("onMain asked")
		return false, nil
	}
	cases := []struct {
		name   string
		kind   RequestKind
		inner  Verdict
		onMain func(Request) (bool, error)
		want   Verdict
	}{
		{"on main", "bug", closing, yes, closing},
		{"not on main", "bug", closing, no, held},
		{"cannot tell, says yes", "bug", closing, cannot, held},
		{"cannot tell, says no", "bug", closing, cannotNo, held},
		{"nothing to ask", "bug", closing, nil, held},
		{"inner does not close", "bug", open, never, open},
	}
	for _, kind := range []RequestKind{"ask", "wake", "parent_reply", "answer", "schedule", "exit_hook", "list_gap", "hello", "rules", "handover", ""} {
		cases = append(cases, struct {
			name   string
			kind   RequestKind
			inner  Verdict
			onMain func(Request) (bool, error)
			want   Verdict
		}{"other kind " + string(kind), kind, closing, never, closing})
	}
	for _, tc := range cases {
		for _, waive := range []bool{false, true} {
			g := NewBugGate(&bugGateRecorder{verdict: tc.inner}, tc.onMain)
			var got Verdict
			var err error
			if waive {
				got, err = g.Waive(bugGateCtx(), bugGateCaller(), bugGateRequest(tc.kind), bugGateReason())
			} else {
				got, err = g.Check(bugGateCtx(), bugGateRequest(tc.kind))
			}
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s (waive %v): %+v, %v; want %+v", tc.name, waive, got, err, tc.want)
			}
		}
	}
}

func TestSrcBugGateInnerErrorClosesNothing(t *testing.T) {
	boom := errors.New("inner failed")
	g := NewBugGate(&bugGateRecorder{verdict: Verdict{Status: "verified", Closes: true}, err: boom},
		func(Request) (bool, error) {
			t.Error("onMain asked")
			return true, nil
		})
	for name, call := range map[string]func() (Verdict, error){
		"check": func() (Verdict, error) { return g.Check(bugGateCtx(), bugGateRequest("bug")) },
		"waive": func() (Verdict, error) {
			return g.Waive(bugGateCtx(), bugGateCaller(), bugGateRequest("bug"), bugGateReason())
		},
	} {
		got, err := call()
		if err != boom || !reflect.DeepEqual(got, Verdict{}) {
			t.Errorf("%s: %+v, %v; want a zero verdict and the inner error itself", name, got, err)
		}
	}
}
