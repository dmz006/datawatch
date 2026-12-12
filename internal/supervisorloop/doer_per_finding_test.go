package supervisorloop

import (
	"context"
	"fmt"
	"testing"
)

type doerStoreFake struct {
	open    map[string]bool
	held    map[string]bool
	created []string
	roles   []string
}

func (s *doerStoreFake) OpenFor(_ context.Context, key string) (bool, error) {
	return s.open[key], nil
}

func (s *doerStoreFake) Create(_ context.Context, role string, f DoerFinding) (string, error) {
	if s.held[f.Key] {
		return "", nil
	}
	s.held[f.Key] = true
	s.open[f.Key] = true
	s.created = append(s.created, f.Key)
	s.roles = append(s.roles, role)
	return fmt.Sprintf("r-%d", len(s.created)), nil
}

func (s *doerStoreFake) Release(_ context.Context, key string) error {
	s.held[key] = false
	return nil
}

// Design piece 17: one doer per finding key.
func TestOneDoerRequestPerFindingKeyInShadow(t *testing.T) {
	ctx := context.Background()
	store := &doerStoreFake{open: map[string]bool{}, held: map[string]bool{}}
	var recorded []DoerDecision
	record := func(d DoerDecision) { recorded = append(recorded, d) }
	a := DoerFinding{Kind: "stalled", Key: "stalled\x1fauto-a", Detail: "no progress"}
	b := DoerFinding{Kind: "stalled", Key: "stalled\x1fauto-b", Detail: "no progress"}

	for _, f := range []DoerFinding{a, b} {
		d, err := RequestDoer(ctx, store, record, f)
		if err != nil {
			t.Fatal(err)
		}
		if !d.WouldStart || d.FindingKey != f.Key || d.RequestID == "" {
			t.Fatalf("finding %q: decision %+v, want a request and a start decision", f.Key, d)
		}
	}
	if len(store.created) != 2 {
		t.Fatalf("two findings made %d requests, want 2", len(store.created))
	}
	for _, role := range store.roles {
		if role != "doer" {
			t.Fatalf("request addressed to %q, want doer", role)
		}
	}

	d, err := RequestDoer(ctx, store, record, a)
	if err != nil {
		t.Fatal(err)
	}
	if d.WouldStart || len(store.created) != 2 {
		t.Fatalf("a second finding with an open key made a request: %+v, %d created", d, len(store.created))
	}

	store.open[a.Key] = false
	if d, err = RequestDoer(ctx, store, record, a); err != nil || d.WouldStart || len(store.created) != 2 {
		t.Fatalf("closed but still reported: decision %+v err %v, %d created, want no request", d, err, len(store.created))
	}
	if err := ReleaseDoer(ctx, store, a.Key); err != nil {
		t.Fatal(err)
	}
	if d, err = RequestDoer(ctx, store, record, a); err != nil || !d.WouldStart || len(store.created) != 3 {
		t.Fatalf("after release: decision %+v err %v, %d created, want a new request", d, err, len(store.created))
	}

	if len(recorded) != 3 {
		t.Fatalf("recorded %d decisions, want one per started doer (3)", len(recorded))
	}
	for i, want := range []string{a.Key, b.Key, a.Key} {
		if recorded[i].FindingKey != want || !recorded[i].WouldStart {
			t.Fatalf("decision %d = %+v, want key %q recorded as a shadow start", i, recorded[i], want)
		}
	}
}
