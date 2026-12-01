package reqsource

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/dmz006/datawatch/internal/delivery"
)

type exitFakeCreator struct {
	calls     int
	order     []string
	returnErr error
	view      delivery.RequestView
	gotCaller delivery.Caller
	gotInput  delivery.CreateInput
}

func (f *exitFakeCreator) Create(ctx context.Context, c delivery.Caller, in delivery.CreateInput) (delivery.RequestView, bool, error) {
	f.calls++
	f.order = append(f.order, "create")
	f.gotCaller = c
	f.gotInput = in
	if f.returnErr != nil {
		return delivery.RequestView{}, false, f.returnErr
	}
	if f.view.ID == "" {
		// First save makes the request; repeats find the same one.
		f.view = delivery.RequestView{Request: delivery.Request{ID: "req-1"}}
		return f.view, true, nil
	}
	return f.view, false, nil
}

type exitFakeMark struct {
	calls int
	err   error
	order *[]string
}

func (m *exitFakeMark) mark() error {
	m.calls++
	*m.order = append(*m.order, "mark")
	return m.err
}

func exitFakeInput() ExitNotifyInput {
	return ExitNotifyInput{
		HookID:           "h-1",
		EndedSessionID:   "s-ended",
		EndedSessionName: "worker",
		Number:           1,
		TargetSessionID:  "s-target",
		TargetLive:       true,
		Message:          "hello",
	}
}

func TestSrcExitHookMarkedFiredOnlyAfterSave(t *testing.T) {
	ctx := context.Background()

	t.Run("save_failure_marks_nothing", func(t *testing.T) {
		fake := &exitFakeCreator{returnErr: delivery.ErrCannotRecord}
		mark := &exitFakeMark{order: &fake.order}
		id, created, err := FireExitNotifyAsk(ctx, fake, exitFakeInput(), mark.mark)
		if !errors.Is(err, delivery.ErrCannotRecord) {
			t.Fatalf("err = %v, want ErrCannotRecord", err)
		}
		if id != "" || created {
			t.Fatalf("id = %q, created = %v, want both zero", id, created)
		}
		if fake.calls != 1 || mark.calls != 0 {
			t.Fatalf("Create = %d, markFired = %d, want 1 and 0", fake.calls, mark.calls)
		}
	})

	t.Run("success_marks_once_after_create", func(t *testing.T) {
		fake := &exitFakeCreator{}
		mark := &exitFakeMark{order: &fake.order}
		id, created, err := FireExitNotifyAsk(ctx, fake, exitFakeInput(), mark.mark)
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if !created || id != "req-1" {
			t.Fatalf("created = %v, id = %q, want true and req-1", created, id)
		}
		if mark.calls != 1 {
			t.Fatalf("markFired calls = %d, want 1", mark.calls)
		}
		if want := []string{"create", "mark"}; !reflect.DeepEqual(fake.order, want) {
			t.Fatalf("order = %v, want %v", fake.order, want)
		}
		wantCaller := delivery.Caller{Kind: delivery.CallerDatawatch, Surface: delivery.SurfaceDaemon}
		if fake.gotCaller != (wantCaller) {
			t.Fatalf("caller = %+v, want %+v", fake.gotCaller, wantCaller)
		}
		in := fake.gotInput
		if in.Kind != delivery.ReqExitHook ||
			in.Role != delivery.RoleSession ||
			in.Scope != (delivery.Scope{Kind: delivery.ScopeSession, ID: "s-target"}) ||
			in.Key != "exit:h-1:s-ended:1" ||
			in.Source != (delivery.SourceRef{Type: "exit_hook", ID: "h-1"}) ||
			in.Content.Ask != "hello" {
			t.Fatalf("input = %+v", in)
		}
	})

	t.Run("mark_failure_then_repeat_is_one_request", func(t *testing.T) {
		fake := &exitFakeCreator{}
		mark := &exitFakeMark{err: errors.New("mark failed"), order: &fake.order}
		id1, created1, err1 := FireExitNotifyAsk(ctx, fake, exitFakeInput(), mark.mark)
		if err1 == nil || id1 != "req-1" || !created1 {
			t.Fatalf("first: id = %q, created = %v, err = %v", id1, created1, err1)
		}
		mark.calls = 0
		id2, created2, err2 := FireExitNotifyAsk(ctx, fake, exitFakeInput(), mark.mark)
		if err2 == nil {
			t.Fatalf("second: err = nil, want the mark error")
		}
		if id2 != id1 || created2 {
			t.Fatalf("second: id = %q, created = %v, want the same request %q and false", id2, created2, id1)
		}
		if mark.calls != 1 {
			t.Fatalf("markFired calls on repeat = %d, want 1", mark.calls)
		}
	})

	t.Run("target_gone_calls_nothing", func(t *testing.T) {
		in := exitFakeInput()
		in.TargetLive = false
		fake := &exitFakeCreator{}
		mark := &exitFakeMark{order: &fake.order}
		id, created, err := FireExitNotifyAsk(ctx, fake, in, mark.mark)
		if !errors.Is(err, ErrExitTargetGone) {
			t.Fatalf("err = %v, want ErrExitTargetGone", err)
		}
		if id != "" || created || fake.calls != 0 || mark.calls != 0 {
			t.Fatalf("id = %q, created = %v, Create = %d, markFired = %d, want all zero", id, created, fake.calls, mark.calls)
		}
	})

	t.Run("empty_message_gets_default_ask", func(t *testing.T) {
		in := exitFakeInput()
		in.Message = ""
		out, err := BuildExitNotifyAsk(in)
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		want := fmt.Sprintf("[exit-hook] session %q exited unexpectedly", in.EndedSessionName)
		if out.Content.Ask != want {
			t.Fatalf("Ask = %q, want %q", out.Content.Ask, want)
		}
	})

	t.Run("bad_input", func(t *testing.T) {
		cases := []struct {
			name   string
			change func(*ExitNotifyInput)
		}{
			{"empty_hook_id", func(i *ExitNotifyInput) { i.HookID = "" }},
			{"empty_ended_session", func(i *ExitNotifyInput) { i.EndedSessionID = "" }},
			{"empty_target", func(i *ExitNotifyInput) { i.TargetSessionID = "" }},
			{"number_below_one", func(i *ExitNotifyInput) { i.Number = 0 }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				in := exitFakeInput()
				tc.change(&in)
				if _, err := BuildExitNotifyAsk(in); !errors.Is(err, delivery.ErrRequestInput) {
					t.Fatalf("err = %v, want ErrRequestInput", err)
				}
			})
		}
	})
}
