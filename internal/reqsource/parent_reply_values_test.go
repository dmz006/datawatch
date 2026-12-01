package reqsource

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/dmz006/datawatch/internal/delivery"
)

type replyFakeCtxKey struct{}

type replyFakeExact struct {
	ctxValue any
	calls    int
	caller   delivery.Caller
	got      delivery.CreateInput
	id       string
	created  bool
	err      error
}

func (f *replyFakeExact) Create(ctx context.Context, c delivery.Caller, in delivery.CreateInput) (delivery.RequestView, bool, error) {
	f.calls++
	f.ctxValue, f.caller, f.got = ctx.Value(replyFakeCtxKey{}), c, in
	return delivery.RequestView{Request: delivery.Request{ID: f.id}}, f.created, f.err
}

func replyFakeGone() ParentReplyInput {
	return ParentReplyInput{
		MessageID: "m-7", ChildSessionID: "child-7", ParentSessionID: "parent-7", Text: "  the reply\n",
		ParentRole: &ParentRole{Role: delivery.Role("r-held"), Scope: delivery.Scope{Kind: delivery.ScopeKind("k-held"), ID: "sc-7"}},
	}
}

func replyFakeWant(role, scopeKind, scopeID string) delivery.CreateInput {
	return delivery.CreateInput{
		Kind:    "parent_reply",
		Role:    delivery.Role(role),
		Scope:   delivery.Scope{Kind: delivery.ScopeKind(scopeKind), ID: scopeID},
		Key:     "reply:m-7",
		Source:  delivery.SourceRef{Type: "reply", ID: "m-7"},
		Content: delivery.RequestContent{Ask: "  the reply\n", Params: map[string]string{"from": "child-7"}},
	}
}

func TestSrcReplyBuildsEveryFieldFromWhatItWasGiven(t *testing.T) {
	live := replyFakeGone()
	live.ParentLive = true
	liveNone := live
	liveNone.ParentRole = nil
	for _, tc := range []struct {
		name string
		in   ParentReplyInput
		want delivery.CreateInput
	}{
		{"gone keeps the held role and scope", replyFakeGone(), replyFakeWant("r-held", "k-held", "sc-7")},
		{"live ignores the held role", live, replyFakeWant("session", "session", "parent-7")},
		{"live needs no held role", liveNone, replyFakeWant("session", "session", "parent-7")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BuildParentReply(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("input = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestSrcReplyRefusals(t *testing.T) {
	without := func(clear func(*ParentReplyInput)) ParentReplyInput {
		in := replyFakeGone()
		in.ParentLive = true
		clear(&in)
		return in
	}
	noRole := replyFakeGone()
	noRole.ParentRole = nil
	badKey := replyFakeGone()
	badKey.MessageID = "has a space"
	_, keyErr := delivery.OccurrenceKey("reply", "has a space")
	for _, tc := range []struct {
		name string
		in   ParentReplyInput
		is   error
		want string
	}{
		{"no message", without(func(i *ParentReplyInput) { i.MessageID = "" }), delivery.ErrRequestInput, "invalid request\nmissing MessageID"},
		{"no child", without(func(i *ParentReplyInput) { i.ChildSessionID = "" }), delivery.ErrRequestInput, "invalid request\nmissing ChildSessionID"},
		{"no parent", without(func(i *ParentReplyInput) { i.ParentSessionID = "" }), delivery.ErrRequestInput, "invalid request\nmissing ParentSessionID"},
		{"no text", without(func(i *ParentReplyInput) { i.Text = "" }), delivery.ErrRequestInput, "invalid request\nmissing Text"},
		{"nothing", ParentReplyInput{}, delivery.ErrRequestInput, "invalid request\nmissing MessageID, ChildSessionID, ParentSessionID, Text"},
		{"gone with no role", noRole, ErrNoParentRole, "the parent session is gone and held no role; nothing was saved"},
		{"id that makes no key", badKey, delivery.ErrRequestInput, keyErr.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BuildParentReply(tc.in)
			if !errors.Is(err, tc.is) || err.Error() != tc.want {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if !reflect.DeepEqual(got, delivery.CreateInput{}) {
				t.Fatalf("input = %#v, want zero", got)
			}
			f := &replyFakeExact{id: "r-1", created: true}
			id, created, err := SaveParentReply(context.Background(), f, tc.in)
			if !errors.Is(err, tc.is) || id != "" || created || f.calls != 0 {
				t.Fatalf("save = %q %v %v after %d calls, want only the refusal", id, created, err, f.calls)
			}
		})
	}
}

func TestSrcSaveParentReplyPassesEverythingOn(t *testing.T) {
	ctx := context.WithValue(context.Background(), replyFakeCtxKey{}, "mine")
	for _, wantCreated := range []bool{true, false} {
		f := &replyFakeExact{id: "r-55", created: wantCreated}
		id, created, err := SaveParentReply(ctx, f, replyFakeGone())
		if err != nil || id != "r-55" || created != wantCreated {
			t.Fatalf("save = %q %v %v, want r-55 %v nil", id, created, err, wantCreated)
		}
		if f.calls != 1 || f.ctxValue != "mine" {
			t.Fatalf("calls = %d, context value = %v", f.calls, f.ctxValue)
		}
		if want := (delivery.Caller{Kind: "datawatch", Surface: "daemon"}); !reflect.DeepEqual(f.caller, want) {
			t.Fatalf("caller = %#v, want %#v", f.caller, want)
		}
		if want := replyFakeWant("r-held", "k-held", "sc-7"); !reflect.DeepEqual(f.got, want) {
			t.Fatalf("input = %#v, want %#v", f.got, want)
		}
	}
}

func TestSrcSaveParentReplyClaimsNothingOnAFailedSave(t *testing.T) {
	boom := errors.New("boom")
	f := &replyFakeExact{id: "r-55", created: true, err: boom}
	id, created, err := SaveParentReply(context.Background(), f, replyFakeGone())
	if !errors.Is(err, boom) || id != "" || created {
		t.Fatalf("save = %q %v %v, want empty, false and the Create error", id, created, err)
	}
}
