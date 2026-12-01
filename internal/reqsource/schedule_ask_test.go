package reqsource

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/delivery"
)

type schedFakeCreator struct {
	byKey     map[string]delivery.RequestView
	inputs    map[string]delivery.CreateInput
	createErr error
	nextID    int
}

func schedFakeNew(createErr error) *schedFakeCreator {
	return &schedFakeCreator{
		byKey:     map[string]delivery.RequestView{},
		inputs:    map[string]delivery.CreateInput{},
		createErr: createErr,
	}
}

func (f *schedFakeCreator) Create(_ context.Context, _ delivery.Caller, in delivery.CreateInput) (delivery.RequestView, bool, error) {
	if f.createErr != nil {
		return delivery.RequestView{}, false, f.createErr
	}
	if v, ok := f.byKey[in.Key]; ok {
		return v, false, nil
	}
	f.nextID++
	v := delivery.RequestView{Request: delivery.Request{ID: "schedFake-" + strconv.Itoa(f.nextID)}}
	f.byKey[in.Key] = v
	f.inputs[in.Key] = in
	return v, true, nil
}

func TestSrcScheduleFireGivesOneAskAcrossACrash(t *testing.T) {
	slot := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	in := ScheduleAskInput{
		ScheduleID: "sch-test-1",
		Slot:       slot,
		Role:       delivery.RoleSupervisor,
		Scope:      delivery.Scope{Kind: delivery.ScopeProject, ID: "proj-a"},
		Text:       "summarize the overnight run and flag the failing test",
	}

	t.Run("one request even when the first fire crashes after saving", func(t *testing.T) {
		f := schedFakeNew(nil)
		advanceCalls := 0
		crash := errors.New("the advance did not get recorded")

		id1, created1, err := FireScheduleAsk(context.Background(), f, in, func() error {
			advanceCalls++
			return crash
		})
		if !errors.Is(err, crash) {
			t.Fatalf("first fire error = %v, want the advance error", err)
		}
		if !created1 {
			t.Fatalf("first fire created=false, want the request made")
		}
		if advanceCalls != 1 {
			t.Fatalf("advance calls after first fire = %d, want 1", advanceCalls)
		}
		if len(f.byKey) != 1 {
			t.Fatalf("requests saved = %d, want 1", len(f.byKey))
		}

		id2, created2, err := FireScheduleAsk(context.Background(), f, in, func() error {
			advanceCalls++
			return nil
		})
		if err != nil {
			t.Fatalf("second fire after the crash: %v", err)
		}
		if id2 != id1 {
			t.Fatalf("second fire ID = %q, want the same %q", id2, id1)
		}
		if created2 {
			t.Fatalf("second fire created=true, want the first request back")
		}
		if advanceCalls != 2 {
			t.Fatalf("advance calls after second fire = %d, want 2", advanceCalls)
		}
		if len(f.byKey) != 1 {
			t.Fatalf("requests saved = %d, want still 1", len(f.byKey))
		}
	})

	t.Run("a save failure calls no advance", func(t *testing.T) {
		f := schedFakeNew(delivery.ErrCannotRecord)
		advanceCalls := 0
		_, _, err := FireScheduleAsk(context.Background(), f, in, func() error {
			advanceCalls++
			return nil
		})
		if !errors.Is(err, delivery.ErrCannotRecord) {
			t.Fatalf("error = %v, want delivery.ErrCannotRecord", err)
		}
		if advanceCalls != 0 {
			t.Fatalf("advance calls on a save failure = %d, want 0", advanceCalls)
		}
		if len(f.byKey) != 0 {
			t.Fatalf("requests saved on a save failure = %d, want 0", len(f.byKey))
		}
	})

	t.Run("two different slots are two requests", func(t *testing.T) {
		f := schedFakeNew(nil)
		ok := func() error { return nil }
		other := in
		other.Slot = slot.Add(time.Minute)

		idA, createdA, err := FireScheduleAsk(context.Background(), f, in, ok)
		if !createdA || err != nil {
			t.Fatalf("first slot: created=%v err=%v, want created with no error", createdA, err)
		}
		idB, createdB, err := FireScheduleAsk(context.Background(), f, other, ok)
		if !createdB || err != nil {
			t.Fatalf("second slot: created=%v err=%v, want created with no error", createdB, err)
		}
		if idA == idB {
			t.Fatalf("two different slots got the same request ID %q", idA)
		}
		if len(f.byKey) != 2 {
			t.Fatalf("requests saved = %d, want 2", len(f.byKey))
		}
	})

	t.Run("the command text sits only in the content", func(t *testing.T) {
		f := schedFakeNew(nil)
		if _, _, err := FireScheduleAsk(context.Background(), f, in, func() error { return nil }); err != nil {
			t.Fatalf("fire: %v", err)
		}
		if len(f.inputs) != 1 {
			t.Fatalf("saved inputs = %d, want 1", len(f.inputs))
		}
		for key, saved := range f.inputs {
			if saved.Content.Ask != in.Text {
				t.Fatalf("Content.Ask = %q, want the command text", saved.Content.Ask)
			}
			fields := []string{key, string(saved.Kind), string(saved.Role), saved.Scope.ID, saved.Key, saved.Source.Type, saved.Source.ID}
			for _, s := range fields {
				if strings.Contains(s, in.Text) {
					t.Fatalf("the command text appears in a readable field: %q", s)
				}
			}
		}
	})
}
