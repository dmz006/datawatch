package reqsource

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/delivery"
)

type replyFakeCreator struct {
	calls   int
	caller  delivery.Caller
	inputs  []delivery.CreateInput
	viewID  string
	created bool
	err     error
}

func (f *replyFakeCreator) Create(_ context.Context, c delivery.Caller, in delivery.CreateInput) (delivery.RequestView, bool, error) {
	f.calls++
	f.caller = c
	f.inputs = append(f.inputs, in)
	if f.err != nil {
		return delivery.RequestView{}, false, f.err
	}
	return delivery.RequestView{Request: delivery.Request{ID: f.viewID}}, f.created, nil
}

func TestSrcReplyToAGoneParentGoesToItsRoleOrErrors(t *testing.T) {
	cases := []struct {
		name      string
		in        ParentReplyInput
		wantErr   error
		wantRole  delivery.Role
		wantScope delivery.Scope
	}{
		{
			name: "live parent",
			in: ParentReplyInput{
				MessageID:       "m-1",
				ChildSessionID:  "s-1",
				ParentSessionID: "p-1",
				ParentLive:      true,
				ParentRole:      &ParentRole{Role: delivery.RoleSupervisor, Scope: delivery.Scope{Kind: delivery.ScopeProject, ID: "pr-9"}},
				Text:            "answer to the parent message words",
			},
			wantRole:  delivery.RoleSession,
			wantScope: delivery.Scope{Kind: delivery.ScopeSession, ID: "p-1"},
		},
		{
			name: "gone parent with a supervisor role",
			in: ParentReplyInput{
				MessageID:       "m-2",
				ChildSessionID:  "s-2",
				ParentSessionID: "p-2",
				ParentRole:      &ParentRole{Role: delivery.RoleSupervisor, Scope: delivery.Scope{Kind: delivery.ScopeProject, ID: "pr-2"}},
				Text:            "hello parent, this is the reply",
			},
			wantRole:  delivery.RoleSupervisor,
			wantScope: delivery.Scope{Kind: delivery.ScopeProject, ID: "pr-2"},
		},
		{
			name:    "gone parent with none",
			in:      ParentReplyInput{MessageID: "m-3", ChildSessionID: "s-3", ParentSessionID: "p-3", Text: "hello"},
			wantErr: ErrNoParentRole,
		},
		{
			name:    "empty message id",
			in:      ParentReplyInput{ChildSessionID: "s-1", ParentSessionID: "p-1", ParentLive: true, Text: "x"},
			wantErr: delivery.ErrRequestInput,
		},
		{
			name:    "empty child session id",
			in:      ParentReplyInput{MessageID: "m-1", ParentSessionID: "p-1", ParentLive: true, Text: "x"},
			wantErr: delivery.ErrRequestInput,
		},
		{
			name:    "empty parent session id",
			in:      ParentReplyInput{MessageID: "m-1", ChildSessionID: "s-1", ParentLive: true, Text: "x"},
			wantErr: delivery.ErrRequestInput,
		},
		{
			name:    "empty text",
			in:      ParentReplyInput{MessageID: "m-1", ChildSessionID: "s-1", ParentSessionID: "p-1", ParentLive: true},
			wantErr: delivery.ErrRequestInput,
		},
	}
	wantCaller := delivery.Caller{Kind: delivery.CallerDatawatch, Surface: delivery.SurfaceDaemon}
	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &replyFakeCreator{viewID: "r-101", created: true}
			id, created, err := SaveParentReply(ctx, f, tc.in)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want errors.Is(%v)", err, tc.wantErr)
				}
				if id != "" || created {
					t.Fatalf("(id=%q, created=%v) on error, want (\"\", false)", id, created)
				}
				if f.calls != 0 {
					t.Fatalf("creator called %d times, want 0", f.calls)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if !created {
				t.Fatal("created = false, want true")
			}
			if id != "r-101" {
				t.Fatalf("requestID = %q, want r-101", id)
			}
			if f.calls != 1 {
				t.Fatalf("creator called %d times, want 1", f.calls)
			}
			if f.caller != wantCaller {
				t.Fatalf("caller = %+v, want %+v", f.caller, wantCaller)
			}
			in := f.inputs[0]
			if in.Kind != delivery.ReqParentReply {
				t.Fatalf("Kind = %q, want %q", in.Kind, delivery.ReqParentReply)
			}
			if in.Role != tc.wantRole {
				t.Fatalf("Role = %q, want %q", in.Role, tc.wantRole)
			}
			if in.Scope != tc.wantScope {
				t.Fatalf("Scope = %+v, want %+v", in.Scope, tc.wantScope)
			}
			if in.Key != "reply:"+tc.in.MessageID {
				t.Fatalf("Key = %q, want reply:%s", in.Key, tc.in.MessageID)
			}
			if in.Source.Type != "reply" || in.Source.ID != tc.in.MessageID {
				t.Fatalf("Source = %+v, want {reply %s}", in.Source, tc.in.MessageID)
			}
			if in.Content.Ask != tc.in.Text {
				t.Fatalf("Content.Ask = %q, want %q", in.Content.Ask, tc.in.Text)
			}
			if len(in.Content.Params) != 1 || in.Content.Params["from"] != tc.in.ChildSessionID {
				t.Fatalf("Content.Params = %+v, want {from:%s}", in.Content.Params, tc.in.ChildSessionID)
			}
			text := strings.ToLower(tc.in.Text)
			for _, field := range []string{strings.ToLower(in.Key), strings.ToLower(in.Source.Type), strings.ToLower(in.Source.ID), strings.ToLower(in.Content.Key), strings.ToLower(in.Content.Detail)} {
				if strings.Contains(field, text) {
					t.Fatalf("reply text leaked outside Content.Ask, found in %q", field)
				}
			}
		})
	}
	t.Run("saved text", func(t *testing.T) {
		got := ParentReplySavedText("r-101")
		want := "Saved as datawatch request r-101. The parent has not received it yet: it counts only when the holder takes it."
		if got != want {
			t.Fatalf("saved text = %q, want %q", got, want)
		}
		if !strings.Contains(got, "r-101") {
			t.Fatalf("saved text %q does not hold the request id", got)
		}
		low := strings.ToLower(got)
		for _, bad := range []string{"sent to", "delivered"} {
			if strings.Contains(low, bad) {
				t.Fatalf("saved text claims %q: %q", bad, got)
			}
		}
	})
}

func TestSrcSaveParentReplyReturnsTheCreateError(t *testing.T) {
	saveErr := errors.New("request store unavailable")
	fake := &replyFakeCreator{err: saveErr, viewID: "req-x"}
	in := ParentReplyInput{
		MessageID:       "m-9",
		ChildSessionID:  "child-1",
		ParentSessionID: "parent-1",
		ParentLive:      true,
		Text:            "the reply text",
	}
	id, created, err := SaveParentReply(context.Background(), fake, in)
	if !errors.Is(err, saveErr) {
		t.Fatalf("error = %v, want the Create error", err)
	}
	if id != "" || created {
		t.Fatalf("id=%q created=%v on a failed save, want empty and false", id, created)
	}
}
