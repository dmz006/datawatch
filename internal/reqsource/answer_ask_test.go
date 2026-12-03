package reqsource

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/delivery"
)

type answerFakeCreator struct {
	calls    []delivery.Caller
	inputs   []delivery.CreateInput
	requests map[string]string
	next     int
	failErr  error
}

func answerFakeNew() *answerFakeCreator {
	return &answerFakeCreator{requests: map[string]string{}}
}

func (f *answerFakeCreator) Create(_ context.Context, c delivery.Caller, in delivery.CreateInput) (delivery.RequestView, bool, error) {
	f.calls = append(f.calls, c)
	f.inputs = append(f.inputs, in)
	if f.failErr != nil {
		err := f.failErr
		f.failErr = nil
		return delivery.RequestView{}, false, err
	}
	if id, ok := f.requests[in.Key]; ok {
		return delivery.RequestView{Request: delivery.Request{ID: id}}, false, nil
	}
	id := fmt.Sprintf("r-fake%d", f.next)
	f.next++
	f.requests[in.Key] = id
	return delivery.RequestView{Request: delivery.Request{ID: id}}, true, nil
}

func TestSrcAnswerAskIsOnePerAnswer(t *testing.T) {
	bg := context.Background()
	daemonCaller := delivery.Caller{Kind: delivery.CallerDatawatch, Surface: delivery.SurfaceDaemon}
	in := AnswerAskInput{
		QuestionID: "q-1",
		AnswerID:   "a-1",
		Role:       delivery.RoleSupervisor,
		Scope:      delivery.Scope{Kind: delivery.ScopeProject, ID: "proj-1"},
		Line:       "the exact answer line the asker should have received",
	}

	fake := answerFakeNew()
	id1, created1, err := SaveAnswerAsk(bg, fake, in)
	if err != nil {
		t.Fatalf("SaveAnswerAsk: %v", err)
	}
	if !created1 {
		t.Fatalf("first save: created = false")
	}

	id2, created2, err := SaveAnswerAsk(bg, fake, in)
	if err != nil {
		t.Fatalf("SaveAnswerAsk repeat: %v", err)
	}
	if created2 {
		t.Fatalf("repeat save: created = true")
	}
	if id2 != id1 {
		t.Fatalf("repeat save: ID %q, want %q", id2, id1)
	}
	if len(fake.requests) != 1 {
		t.Fatalf("requests saved = %d, want 1", len(fake.requests))
	}

	other := in
	other.AnswerID = "a-2"
	id3, created3, err := SaveAnswerAsk(bg, fake, other)
	if err != nil {
		t.Fatalf("SaveAnswerAsk second answer: %v", err)
	}
	if !created3 {
		t.Fatalf("second answer: created = false")
	}
	if id3 == id1 {
		t.Fatalf("second answer: ID %q, want a new one", id3)
	}
	if len(fake.requests) != 2 {
		t.Fatalf("requests saved = %d, want 2", len(fake.requests))
	}

	for i, c := range fake.calls {
		if !reflect.DeepEqual(c, daemonCaller) {
			t.Fatalf("call %d: caller seen = %#v, want the datawatch daemon caller", i, c)
		}
	}

	built := fake.inputs[0]
	if built.Kind != delivery.ReqAnswer {
		t.Fatalf("Kind = %q, want answer", built.Kind)
	}
	if built.Key != "answer:q-1:a-1" {
		t.Fatalf("Key = %q, want answer:q-1:a-1", built.Key)
	}
	if built.Source != (delivery.SourceRef{Type: "question", ID: "q-1"}) {
		t.Fatalf("Source = %#v", built.Source)
	}
	if built.Role != in.Role {
		t.Fatalf("Role = %q, want %q", built.Role, in.Role)
	}
	if built.Scope != in.Scope {
		t.Fatalf("Scope = %#v, want %#v", built.Scope, in.Scope)
	}
	if built.Content.Ask != in.Line {
		t.Fatalf("Content.Ask = %q, want the exact line", built.Content.Ask)
	}
	if built.Content.Key != "" || built.Content.Detail != "" || built.Content.ProjectDir != "" ||
		len(built.Content.Params) != 0 || len(built.Content.ClaimedNames) != 0 {
		t.Fatalf("other content fields set: %#v", built.Content)
	}
	for _, readable := range []string{built.Key, built.Source.Type, built.Source.ID, built.Scope.ID, string(built.Role)} {
		if strings.Contains(readable, in.Line) {
			t.Fatalf("the line must only be in Content, found in %q", readable)
		}
	}

	failing := answerFakeNew()
	failing.failErr = delivery.ErrCannotRecord
	fid, fcreated, ferr := SaveAnswerAsk(bg, failing, in)
	if ferr != delivery.ErrCannotRecord {
		t.Fatalf("Create failing: error = %v, want %v", ferr, delivery.ErrCannotRecord)
	}
	if fcreated {
		t.Fatalf("Create failing: created = true")
	}
	if fid != "" {
		t.Fatalf("Create failing: ID = %q, want empty", fid)
	}
	if len(failing.requests) != 0 {
		t.Fatalf("Create failing: requests saved = %d, want 0", len(failing.requests))
	}
}

func TestSrcAnswerAskRefusesMissingOrBadInput(t *testing.T) {
	good := AnswerAskInput{QuestionID: "q-1", AnswerID: "a-1", Role: delivery.RoleSession,
		Scope: delivery.Scope{Kind: delivery.ScopeSession, ID: "s-1"}, Line: "answer: yes"}
	bad := map[string]func(*AnswerAskInput){
		"no question": func(in *AnswerAskInput) { in.QuestionID = "" },
		"no answer":   func(in *AnswerAskInput) { in.AnswerID = "" },
		"no role":     func(in *AnswerAskInput) { in.Role = "" },
		"no scope":    func(in *AnswerAskInput) { in.Scope.ID = "" },
		"bad scope":   func(in *AnswerAskInput) { in.Scope.ID = "two words" },
		"no line":     func(in *AnswerAskInput) { in.Line = "" },
	}
	for name, spoil := range bad {
		in := good
		spoil(&in)
		fake := answerFakeNew()
		id, created, err := SaveAnswerAsk(context.Background(), fake, in)
		if !errors.Is(err, delivery.ErrRequestInput) || id != "" || created || len(fake.requests) != 0 {
			t.Fatalf("%s: id=%q created=%v saved=%d err=%v, want a refusal and nothing saved", name, id, created, len(fake.requests), err)
		}
	}
}

func TestSrcAnswerAskKeepsTheCallerRole(t *testing.T) {
	in := AnswerAskInput{
		QuestionID: "q-2",
		AnswerID:   "a-2",
		Role:       delivery.RoleWorker,
		Scope:      delivery.Scope{Kind: delivery.ScopeProject, ID: "proj-1"},
		Line:       "the answer for a worker",
	}
	fake := answerFakeNew()
	if _, _, err := SaveAnswerAsk(context.Background(), fake, in); err != nil {
		t.Fatalf("SaveAnswerAsk: %v", err)
	}
	if len(fake.inputs) != 1 {
		t.Fatalf("saved requests = %d, want 1", len(fake.inputs))
	}
	if got := fake.inputs[0].Role; got != delivery.RoleWorker {
		t.Fatalf("Role = %q, want the caller's role %q", got, delivery.RoleWorker)
	}
}
