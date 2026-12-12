package reqsource

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/dmz006/datawatch/internal/delivery"
)

type bugFakeCtxKey struct{}

type bugFakeExact struct {
	ctxValue any
	calls    int
	caller   delivery.Caller
	got      delivery.CreateInput
	id       string
	created  bool
	err      error
}

func (f *bugFakeExact) Create(ctx context.Context, c delivery.Caller, in delivery.CreateInput) (delivery.RequestView, bool, error) {
	f.calls++
	f.ctxValue, f.caller, f.got = ctx.Value(bugFakeCtxKey{}), c, in
	return delivery.RequestView{Request: delivery.Request{ID: f.id}}, f.created, f.err
}

func bugFakeInput() BugAskInput {
	return BugAskInput{
		IntakeRecordID: "rec-7", Number: 12, ProjectID: "proj-7", ProjectDir: "/w/seven",
		Title: " It broke\n", Summary: "Twice. ",
	}
}

func bugFakeWant() delivery.CreateInput {
	return delivery.CreateInput{
		Kind:   "bug",
		Role:   "supervisor",
		Scope:  delivery.Scope{Kind: "project", ID: "proj-7"},
		Key:    "bug:rec-7:12",
		Source: delivery.SourceRef{Type: "bug", ID: "rec-7"},
		Content: delivery.RequestContent{
			Ask:        "Act on the bug filed as Automaton rec-7.",
			Detail:     " It broke\n\n\nTwice. ",
			ProjectDir: "/w/seven",
		},
	}
}

func TestSrcBugAskSetsExactlyTheseFields(t *testing.T) {
	got, err := BuildBugAsk(bugFakeInput())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, bugFakeWant()) {
		t.Fatalf("input = %#v, want %#v", got, bugFakeWant())
	}
	first := bugFakeInput()
	first.Number = 1
	if got, err := BuildBugAsk(first); err != nil || got.Key != "bug:rec-7:1" {
		t.Fatalf("first occurrence: key = %q, error = %v", got.Key, err)
	}
}

// Per the 02-F007 piece-17 design: the bug ask's Role is carried as-is; empty means the supervisor.
func TestSrcBugAskRoleIsCarriedAndEmptyMeansSupervisor(t *testing.T) {
	in := bugFakeInput()
	if got, err := BuildBugAsk(in); err != nil || got.Role != delivery.RoleSupervisor {
		t.Fatalf("empty Role = %q, error = %v, want the supervisor", got.Role, err)
	}
	in.Role = delivery.RoleDoer
	if got, err := BuildBugAsk(in); err != nil || got.Role != delivery.RoleDoer {
		t.Fatalf("Role = %q, error = %v, want the doer carried", got.Role, err)
	}
}

func TestSrcBugAskRefusalsSayWhichAndBuildNothing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spoil func(*BugAskInput)
		is    error
		want  string
	}{
		{"no project", func(in *BugAskInput) { in.ProjectID = "" }, ErrBugNoProject, "the bug has no linked project; nothing was saved"},
		{"nothing at all", func(in *BugAskInput) { *in = BugAskInput{} }, ErrBugNoProject, "the bug has no linked project; nothing was saved"},
		{"no record", func(in *BugAskInput) { in.IntakeRecordID = "" }, delivery.ErrRequestInput, "invalid request: the bug has no intake record id"},
		{"number zero", func(in *BugAskInput) { in.Number = 0 }, delivery.ErrRequestInput, "invalid request: the bug occurrence number must be at least 1"},
		{"number negative", func(in *BugAskInput) { in.Number = -3 }, delivery.ErrRequestInput, "invalid request: the bug occurrence number must be at least 1"},
		{"bad project", func(in *BugAskInput) { in.ProjectID = "two words" }, delivery.ErrRequestInput,
			"invalid request: invalid request\na scope ID is 1 to 128 of letters, digits, dot, colon, dash and underscore"},
		{"bad record", func(in *BugAskInput) { in.IntakeRecordID = "two words" }, delivery.ErrRequestInput,
			"invalid request: invalid request\nan occurrence key part must be an identifier, not 9 other characters"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := bugFakeInput()
			tc.spoil(&in)
			got, err := BuildBugAsk(in)
			if !errors.Is(err, tc.is) || err.Error() != tc.want {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if !reflect.DeepEqual(got, delivery.CreateInput{}) {
				t.Fatalf("input = %#v, want zero", got)
			}
			f := &bugFakeExact{id: "r-1", created: true}
			id, created, err := SaveBugAsk(context.Background(), f, in)
			if !errors.Is(err, tc.is) || id != "" || created || f.calls != 0 {
				t.Fatalf("save = %q %v %v after %d calls, want only the refusal", id, created, err, f.calls)
			}
		})
	}
}

func TestSrcSaveBugAskPassesEverythingOn(t *testing.T) {
	ctx := context.WithValue(context.Background(), bugFakeCtxKey{}, "mine")
	for _, wantCreated := range []bool{true, false} {
		f := &bugFakeExact{id: "r-9", created: wantCreated}
		id, created, err := SaveBugAsk(ctx, f, bugFakeInput())
		if err != nil || id != "r-9" || created != wantCreated {
			t.Fatalf("save = %q %v %v, want r-9 %v nil", id, created, err, wantCreated)
		}
		if f.calls != 1 || f.ctxValue != "mine" {
			t.Fatalf("calls = %d, context value = %v", f.calls, f.ctxValue)
		}
		if want := (delivery.Caller{Kind: "datawatch", Surface: "daemon"}); !reflect.DeepEqual(f.caller, want) {
			t.Fatalf("caller = %#v, want %#v", f.caller, want)
		}
		if !reflect.DeepEqual(f.got, bugFakeWant()) {
			t.Fatalf("input = %#v, want %#v", f.got, bugFakeWant())
		}
	}
}

func TestSrcSaveBugAskClaimsNothingOnAFailedSave(t *testing.T) {
	boom := errors.New("boom")
	f := &bugFakeExact{id: "r-9", created: true, err: boom}
	id, created, err := SaveBugAsk(context.Background(), f, bugFakeInput())
	if !errors.Is(err, boom) || id != "" || created || f.calls != 1 {
		t.Fatalf("save = %q %v %v, want empty, false and the Create error", id, created, err)
	}
}
