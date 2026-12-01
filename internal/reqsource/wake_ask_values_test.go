package reqsource

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/dmz006/datawatch/internal/delivery"
)

type wakeFakeCtxKey struct{}

type wakeFakeExact struct {
	calls    int
	ctxValue any
	got      delivery.Condition
	id       string
	created  bool
	err      error
}

func (f *wakeFakeExact) Observe(ctx context.Context, cond delivery.Condition) (delivery.RequestView, bool, error) {
	f.calls++
	f.ctxValue, f.got = ctx.Value(wakeFakeCtxKey{}), cond
	return delivery.RequestView{Request: delivery.Request{ID: f.id}}, f.created, f.err
}

func wakeFakeInput() WakeAskInput {
	return WakeAskInput{ProjectID: "proj_a", Kind: "task.failed", AutomatonID: "auto-1", TaskID: "task-9", Holds: true,
		Lines: []string{" first line", "second; with its own mark "}}
}

func wakeFakeWant(id, project, source, ask string) delivery.CreateInput {
	return delivery.CreateInput{
		Kind:    "wake",
		Role:    "supervisor",
		Scope:   delivery.Scope{Kind: "project", ID: project},
		Key:     id,
		Source:  delivery.SourceRef{Type: "wake", ID: source},
		Content: delivery.RequestContent{Ask: ask},
	}
}

func TestSrcWakeEveryIDPartAndField(t *testing.T) {
	const spoken = "supervisor wake:  first line; second; with its own mark "
	for _, tc := range []struct {
		name     string
		change   func(*WakeAskInput)
		id       string
		project  string
		sourceID string
		ask      string
	}{
		{"task", func(*WakeAskInput) {}, "wake:proj_a:task.failed:auto-1:task-9", "proj_a", "auto-1", spoken},
		{"another project", func(in *WakeAskInput) { in.ProjectID = "proj_b" }, "wake:proj_b:task.failed:auto-1:task-9", "proj_b", "auto-1", spoken},
		{"another kind", func(in *WakeAskInput) { in.Kind = "task.stuck" }, "wake:proj_a:task.stuck:auto-1:task-9", "proj_a", "auto-1", spoken},
		{"automaton level, not holding", func(in *WakeAskInput) { in.TaskID, in.Holds = "", false }, "wake:proj_a:task.failed:auto-1", "proj_a", "auto-1", spoken},
		{"project level, no lines", func(in *WakeAskInput) { in.AutomatonID, in.TaskID, in.Lines = "", "", nil }, "wake:proj_a:task.failed", "proj_a", "proj_a", "supervisor wake: task.failed"},
		{"empty list of lines", func(in *WakeAskInput) { in.Lines = []string{} }, "wake:proj_a:task.failed:auto-1:task-9", "proj_a", "auto-1", "supervisor wake: task.failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := wakeFakeInput()
			tc.change(&in)
			cond, err := BuildWakeCondition(in)
			if err != nil {
				t.Fatal(err)
			}
			if cond.ID != tc.id || cond.Holds != in.Holds || cond.Value != "" {
				t.Fatalf("condition = %q holds %v value %q, want %q holds %v", cond.ID, cond.Holds, cond.Value, tc.id, in.Holds)
			}
			want := wakeFakeWant(tc.id, tc.project, tc.sourceID, tc.ask)
			for _, episode := range []int{1, 9} {
				if got := cond.Request(episode); !reflect.DeepEqual(got, want) {
					t.Fatalf("request %d = %#v, want %#v", episode, got, want)
				}
			}
		})
	}
}

func TestSrcWakeRefusalsSayWhichAndNeverReachTheStore(t *testing.T) {
	const badScope = "wake condition: invalid request\na scope ID is 1 to 128 of letters, digits, dot, colon, dash and underscore"
	for _, tc := range []struct {
		name  string
		spoil func(*WakeAskInput)
		is    error
		want  string
	}{
		{"forwarded", func(in *WakeAskInput) { in.Forwarded = true }, delivery.ErrCrossHost, "wake condition: forwarded event: " + wakeFakeCrossHost},
		{"forwarded and empty", func(in *WakeAskInput) { *in = WakeAskInput{Forwarded: true} }, delivery.ErrCrossHost, "wake condition: forwarded event: " + wakeFakeCrossHost},
		{"no project", func(in *WakeAskInput) { in.ProjectID = "" }, delivery.ErrRequestInput, "wake condition: missing ProjectID: invalid request"},
		{"no kind", func(in *WakeAskInput) { in.Kind = "" }, delivery.ErrRequestInput, "wake condition: missing Kind: invalid request"},
		{"task without automaton", func(in *WakeAskInput) { in.AutomatonID = "" }, delivery.ErrRequestInput, "wake condition: TaskID requires AutomatonID: invalid request"},
		{"project is a key part but no scope ID", func(in *WakeAskInput) { in.ProjectID = "proj@a" }, delivery.ErrRequestInput, badScope},
		{"kind makes no key", func(in *WakeAskInput) { in.Kind = "two words" }, delivery.ErrRequestInput,
			"wake condition: invalid request\nan occurrence key part must be an identifier, not 9 other characters"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := wakeFakeInput()
			tc.spoil(&in)
			cond, err := BuildWakeCondition(in)
			if !errors.Is(err, tc.is) || err.Error() != tc.want {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if cond.ID != "" || cond.Holds || cond.Value != "" || cond.Request != nil {
				t.Fatalf("condition = %+v, want zero", cond)
			}
			f := &wakeFakeExact{id: "r-1", created: true}
			id, created, err := ObserveWake(context.Background(), f, in)
			if !errors.Is(err, tc.is) || id != "" || created || f.calls != 0 {
				t.Fatalf("observe = %q %v %v after %d calls, want only the refusal", id, created, err, f.calls)
			}
		})
	}
}

const wakeFakeCrossHost = "tracked requests to or from another datawatch computer are not supported yet; nothing was saved"

func TestSrcObserveWakeReturnsOnlyWhatTheStoreMade(t *testing.T) {
	ctx := context.WithValue(context.Background(), wakeFakeCtxKey{}, "mine")
	boom := errors.New("store down")
	quiet := wakeFakeInput()
	quiet.Holds = false
	for _, tc := range []struct {
		name        string
		in          WakeAskInput
		store       wakeFakeExact
		wantID      string
		wantCreated bool
		wantErr     string
	}{
		{"made", wakeFakeInput(), wakeFakeExact{id: "r-4", created: true}, "r-4", true, ""},
		{"not made", wakeFakeInput(), wakeFakeExact{id: "r-4"}, "", false, ""},
		{"not holding is still observed", quiet, wakeFakeExact{}, "", false, ""},
		{"not holding, store says made", quiet, wakeFakeExact{id: "r-5", created: true}, "r-5", true, ""},
		{"store fails", wakeFakeInput(), wakeFakeExact{id: "r-4", created: true, err: boom}, "", false, "observe wake: store down"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.store
			id, created, err := ObserveWake(ctx, &f, tc.in)
			if tc.wantErr == "" && err != nil {
				t.Fatal(err)
			}
			if tc.wantErr != "" && (!errors.Is(err, boom) || err.Error() != tc.wantErr) {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
			if id != tc.wantID || created != tc.wantCreated {
				t.Fatalf("observe = %q %v, want %q %v", id, created, tc.wantID, tc.wantCreated)
			}
			if f.calls != 1 || f.ctxValue != "mine" {
				t.Fatalf("calls = %d, context value = %v", f.calls, f.ctxValue)
			}
			if f.got.ID != "wake:proj_a:task.failed:auto-1:task-9" || f.got.Holds != tc.in.Holds || f.got.Request == nil {
				t.Fatalf("observed condition = %+v", f.got)
			}
		})
	}
}
