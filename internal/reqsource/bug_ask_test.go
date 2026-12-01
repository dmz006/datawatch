package reqsource

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/delivery"
)

type bugFakeCreator struct {
	calls  int
	caller delivery.Caller
	byKey  map[string]string
	nextID int
}

func bugFakeNew() *bugFakeCreator {
	return &bugFakeCreator{byKey: map[string]string{}}
}

func (f *bugFakeCreator) Create(ctx context.Context, c delivery.Caller, in delivery.CreateInput) (delivery.RequestView, bool, error) {
	f.calls++
	f.caller = c
	if id, ok := f.byKey[in.Key]; ok {
		return delivery.RequestView{Request: delivery.Request{ID: id}}, false, nil
	}
	f.nextID++
	id := "req-" + strconv.Itoa(f.nextID)
	f.byKey[in.Key] = id
	return delivery.RequestView{Request: delivery.Request{ID: id}}, true, nil
}

func TestSrcBugAskGoesToTheProjectSupervisor(t *testing.T) {
	ctx := context.Background()
	in := BugAskInput{
		IntakeRecordID: "rec-1",
		Number:         1,
		ProjectID:      "proj-1",
		ProjectDir:     "/tmp/proj1",
		Title:          "It crashed",
		Summary:        "The thing went away",
	}

	got, err := BuildBugAsk(in)
	if err != nil {
		t.Fatalf("BuildBugAsk: %v", err)
	}
	wantKey, kerr := delivery.OccurrenceKey("bug", in.IntakeRecordID, "1")
	if kerr != nil {
		t.Fatalf("wantKey: %v", kerr)
	}
	if got.Kind != delivery.ReqBug {
		t.Errorf("Kind = %q, want %q", got.Kind, delivery.ReqBug)
	}
	if got.Role != delivery.RoleSupervisor {
		t.Errorf("Role = %q, want %q", got.Role, delivery.RoleSupervisor)
	}
	if got.Scope.Kind != delivery.ScopeProject || got.Scope.ID != "proj-1" {
		t.Errorf("Scope = %+v, want {project proj-1}", got.Scope)
	}
	if got.Key != wantKey {
		t.Errorf("Key = %q, want %q", got.Key, wantKey)
	}
	if got.Source.Type != "bug" || got.Source.ID != "rec-1" {
		t.Errorf("Source = %+v, want {bug rec-1}", got.Source)
	}
	if want := "Act on the bug filed as Automaton rec-1."; got.Content.Ask != want {
		t.Errorf("Content.Ask = %q, want %q", got.Content.Ask, want)
	}
	if want := "It crashed\n\nThe thing went away"; got.Content.Detail != want {
		t.Errorf("Content.Detail = %q, want %q", got.Content.Detail, want)
	}
	if got.Content.ProjectDir != "/tmp/proj1" {
		t.Errorf("Content.ProjectDir = %q, want %q", got.Content.ProjectDir, "/tmp/proj1")
	}

	words := []string{in.Title, in.Summary}
	leak := func(field, val string) {
		for _, w := range words {
			if strings.Contains(val, w) {
				t.Errorf("%s = %q holds user words: %q", field, val, w)
			}
		}
	}
	leak("Key", got.Key)
	leak("Scope.ID", got.Scope.ID)
	leak("Source.Type", got.Source.Type)
	leak("Source.ID", got.Source.ID)
	if !strings.Contains(got.Content.Detail, in.Title) || !strings.Contains(got.Content.Detail, in.Summary) {
		t.Errorf("Content.Detail = %q is missing the title or summary", got.Content.Detail)
	}

	fake := bugFakeNew()
	id1, created1, err := SaveBugAsk(ctx, fake, in)
	if err != nil {
		t.Fatalf("first SaveBugAsk: %v", err)
	}
	if !created1 {
		t.Errorf("first save created = false, want true")
	}
	if fake.caller.Kind != delivery.CallerDatawatch || fake.caller.Surface != delivery.SurfaceDaemon {
		t.Errorf("Caller = %+v, want {datawatch daemon}", fake.caller)
	}
	id2, created2, err := SaveBugAsk(ctx, fake, in)
	if err != nil {
		t.Fatalf("second SaveBugAsk: %v", err)
	}
	if created2 {
		t.Errorf("second save created = true, want false")
	}
	if id2 != id1 {
		t.Errorf("second save id = %q, want %q (same request)", id2, id1)
	}
	if fake.calls != 2 {
		t.Errorf("fake calls = %d, want 2", fake.calls)
	}

	in2 := in
	in2.Number = 2
	id3, created3, err := SaveBugAsk(ctx, fake, in2)
	if err != nil {
		t.Fatalf("number-2 SaveBugAsk: %v", err)
	}
	if !created3 {
		t.Errorf("number-2 created = false, want true")
	}
	if id3 == id1 {
		t.Errorf("number-2 id = %q, same as the first; want another request", id3)
	}

	noProj := bugFakeNew()
	nop := in
	nop.ProjectID = ""
	if _, _, err := SaveBugAsk(ctx, noProj, nop); !errors.Is(err, ErrBugNoProject) {
		t.Errorf("no project: err = %v, want ErrBugNoProject", err)
	}
	if noProj.calls != 0 {
		t.Errorf("no project: fake calls = %d, want 0", noProj.calls)
	}
}
