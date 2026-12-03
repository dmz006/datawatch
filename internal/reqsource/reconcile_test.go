package reqsource

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func recFakeHash(key string) string { return "h:" + key }

type recFakeSource struct {
	name       string
	occs       []string
	listErr    error
	created    int
	createdKey string
	createErr  error
	notCreated bool
}

func (s *recFakeSource) occurrenceSource() OccurrenceSource {
	return OccurrenceSource{
		Name: s.name,
		List: func(context.Context) ([]SourceOccurrence, error) {
			if s.listErr != nil {
				return nil, s.listErr
			}
			out := make([]SourceOccurrence, len(s.occs))
			for i, key := range s.occs {
				out[i] = SourceOccurrence{
					Key: key,
					Create: func(context.Context) (bool, error) {
						s.created++
						s.createdKey = key
						if s.createErr != nil {
							return false, s.createErr
						}
						return !s.notCreated, nil
					},
				}
			}
			return out, nil
		},
	}
}

func recFakeKeys(prefix string, n int) []string {
	keys := make([]string, n)
	for i := range keys {
		keys[i] = fmt.Sprintf("%s-%d", prefix, i)
	}
	return keys
}

func recFakeHashSet(keys []string) map[string]bool {
	set := make(map[string]bool, len(keys))
	for _, k := range keys {
		set[recFakeHash(k)] = true
	}
	return set
}

type recFakeStore struct {
	enabledBefore bool
	enabledErr    error
	mark          SourceMark
	found         bool
	loadErr       error
	saveErr       error
	saveCount     int
	lastSaved     SourceMark
}

func (s *recFakeStore) EnabledBefore() (bool, error) { return s.enabledBefore, s.enabledErr }
func (s *recFakeStore) Load() (SourceMark, bool, error) {
	return s.mark, s.found, s.loadErr
}
func (s *recFakeStore) Save(m SourceMark) error {
	s.saveCount++
	s.lastSaved = m
	return s.saveErr
}

type recFakeSeen struct {
	keys map[string]bool
	err  error
}

func (s *recFakeSeen) Has(_ context.Context, key string) (bool, error) {
	if s.err != nil {
		return false, s.err
	}
	return s.keys[key], nil
}

type recFakeAlarm struct {
	open       bool
	openErr    error
	raiseErr   error
	raiseCalls []int
}

func (a *recFakeAlarm) Open() (bool, error) { return a.open, a.openErr }
func (a *recFakeAlarm) Raise(waiting int) error {
	a.raiseCalls = append(a.raiseCalls, waiting)
	return a.raiseErr
}

func TestSrcReconcileStartMarkStopsTheStorm(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	hash := recFakeHash

	t.Run("first pass over 1000 old occurrences captures all and creates nothing", func(t *testing.T) {
		old := recFakeKeys("old", 1000)
		src := &recFakeSource{name: "a", occs: old}
		store := &recFakeStore{}
		res, err := Reconcile(ctx, store, &recFakeSeen{keys: map[string]bool{}}, &recFakeAlarm{},
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if err != nil {
			t.Fatalf("Reconcile() error = %v, want nil", err)
		}
		if res.Created != 0 {
			t.Errorf("Created = %d, want 0", res.Created)
		}
		if res.Captured != 1000 {
			t.Errorf("Captured = %d, want 1000", res.Captured)
		}
		if store.saveCount != 1 {
			t.Errorf("Save count = %d, want 1", store.saveCount)
		}
		if src.created != 0 {
			t.Errorf("Create calls = %d, want 0", src.created)
		}
	})

	t.Run("second pass creates exactly the one new occurrence and a seen pass creates nothing", func(t *testing.T) {
		old := recFakeKeys("old", 1000)
		all := append(append([]string{}, old...), "new-1")
		store := &recFakeStore{
			enabledBefore: true,
			found:         true,
			mark: SourceMark{Sources: map[string]SourceCapture{
				"a": {At: now, Keys: recFakeHashSet(old)},
			}},
		}
		src := &recFakeSource{name: "a", occs: all}
		alarm := &recFakeAlarm{}
		res, err := Reconcile(ctx, store, &recFakeSeen{keys: map[string]bool{}}, alarm,
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if err != nil {
			t.Fatalf("Reconcile() error = %v, want nil", err)
		}
		if res.Created != 1 {
			t.Fatalf("Created = %d, want 1", res.Created)
		}
		if src.createdKey != "new-1" {
			t.Errorf("created key = %q, want %q", src.createdKey, "new-1")
		}
		if store.saveCount != 0 {
			t.Errorf("Save count = %d, want 0 (nothing new captured)", store.saveCount)
		}

		seen := &recFakeSeen{keys: map[string]bool{"new-1": true}}
		src3 := &recFakeSource{name: "a", occs: all}
		res3, err := Reconcile(ctx, store, seen, alarm,
			hash, []OccurrenceSource{src3.occurrenceSource()}, now)
		if err != nil {
			t.Fatalf("Reconcile() error = %v, want nil", err)
		}
		if res3.Created != 0 {
			t.Errorf("Created = %d, want 0 once seen", res3.Created)
		}
		if src3.created != 0 {
			t.Errorf("Create calls = %d, want 0 once seen", src3.created)
		}
	})

	t.Run("500 later occurrences create 50 and raise once, an open alarm blocks the next pass", func(t *testing.T) {
		old := recFakeKeys("old", 1000)
		later := recFakeKeys("late", 500)
		all := append(append([]string{}, old...), later...)
		store := &recFakeStore{
			enabledBefore: true,
			found:         true,
			mark: SourceMark{Sources: map[string]SourceCapture{
				"a": {At: now, Keys: recFakeHashSet(old)},
			}},
		}
		src := &recFakeSource{name: "a", occs: all}
		alarm := &recFakeAlarm{}
		res, err := Reconcile(ctx, store, &recFakeSeen{keys: map[string]bool{}}, alarm,
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if err != nil {
			t.Fatalf("Reconcile() error = %v, want nil", err)
		}
		if res.Created != 50 {
			t.Errorf("Created = %d, want 50", res.Created)
		}
		if res.Waiting != 450 {
			t.Errorf("Waiting = %d, want 450", res.Waiting)
		}
		if len(alarm.raiseCalls) != 1 || alarm.raiseCalls[0] != 450 {
			t.Errorf("Raise calls = %v, want [450]", alarm.raiseCalls)
		}

		seen := &recFakeSeen{keys: map[string]bool{}}
		for _, k := range recFakeKeys("late", 50) {
			seen.keys[k] = true
		}
		src2 := &recFakeSource{name: "a", occs: all}
		alarm2 := &recFakeAlarm{open: true}
		res2, err := Reconcile(ctx, store, seen, alarm2,
			hash, []OccurrenceSource{src2.occurrenceSource()}, now)
		if err != nil {
			t.Fatalf("Reconcile() error = %v, want nil", err)
		}
		if res2.Created != 0 {
			t.Errorf("Created with open alarm = %d, want 0", res2.Created)
		}
		if res2.Waiting != 450 {
			t.Errorf("Waiting with open alarm = %d, want 450", res2.Waiting)
		}
		if len(alarm2.raiseCalls) != 0 {
			t.Errorf("Raise calls with open alarm = %v, want none", alarm2.raiseCalls)
		}
	})

	t.Run("not found but enabled before is an error with no Save", func(t *testing.T) {
		src := &recFakeSource{name: "a", occs: recFakeKeys("old", 5)}
		store := &recFakeStore{enabledBefore: true, found: false}
		alarm := &recFakeAlarm{}
		res, err := Reconcile(ctx, store, &recFakeSeen{keys: map[string]bool{}}, alarm,
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if !errors.Is(err, ErrNoSourceMark) {
			t.Fatalf("error = %v, want ErrNoSourceMark", err)
		}
		if res.Created != 0 {
			t.Errorf("Created = %d, want 0", res.Created)
		}
		if store.saveCount != 0 {
			t.Errorf("Save count = %d, want 0", store.saveCount)
		}
		if src.created != 0 {
			t.Errorf("Create calls = %d, want 0", src.created)
		}
	})

	t.Run("Save failure on capture creates nothing", func(t *testing.T) {
		src := &recFakeSource{name: "a", occs: recFakeKeys("old", 3)}
		saveErr := errors.New("mark store unavailable")
		store := &recFakeStore{saveErr: saveErr}
		res, err := Reconcile(ctx, store, &recFakeSeen{keys: map[string]bool{}}, &recFakeAlarm{},
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if !errors.Is(err, saveErr) {
			t.Fatalf("error = %v, want the Save error", err)
		}
		if res.Created != 0 {
			t.Errorf("Created = %d, want 0", res.Created)
		}
		if src.created != 0 {
			t.Errorf("Create calls = %d, want 0", src.created)
		}
	})

	t.Run("a source added after the first pass is captured, not created", func(t *testing.T) {
		store := &recFakeStore{
			enabledBefore: true,
			found:         true,
			mark: SourceMark{Sources: map[string]SourceCapture{
				"a": {At: now, Keys: recFakeHashSet(recFakeKeys("old", 2))},
			}},
		}
		a := &recFakeSource{name: "a", occs: recFakeKeys("old", 2)}
		b := &recFakeSource{name: "b", occs: recFakeKeys("b", 3)}
		res, err := Reconcile(ctx, store, &recFakeSeen{keys: map[string]bool{}}, &recFakeAlarm{},
			hash, []OccurrenceSource{a.occurrenceSource(), b.occurrenceSource()}, now)
		if err != nil {
			t.Fatalf("Reconcile() error = %v, want nil", err)
		}
		if res.Created != 0 {
			t.Errorf("Created = %d, want 0", res.Created)
		}
		if res.Captured != 3 {
			t.Errorf("Captured = %d, want 3 (only the new source's keys)", res.Captured)
		}
		if b.created != 0 {
			t.Errorf("Create calls on new source = %d, want 0", b.created)
		}
		if store.saveCount != 1 {
			t.Errorf("Save count = %d, want 1", store.saveCount)
		}
	})

	t.Run("a failing List does not capture that source", func(t *testing.T) {
		down := errors.New("upstream down")
		src := &recFakeSource{name: "a", occs: recFakeKeys("old", 2), listErr: down}
		store := &recFakeStore{}
		res, err := Reconcile(ctx, store, &recFakeSeen{keys: map[string]bool{}}, &recFakeAlarm{},
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if err == nil {
			t.Fatal("Reconcile() error = nil, want the List error")
		}
		if !errors.Is(err, down) {
			t.Errorf("error = %v, want it to wrap the List error", err)
		}
		if res.Created != 0 {
			t.Errorf("Created = %d, want 0", res.Created)
		}
		if store.saveCount != 0 {
			t.Errorf("Save count = %d, want 0 (a failing source is not captured)", store.saveCount)
		}

		src.listErr = nil
		store.enabledBefore = true
		store.found = true
		res2, err := Reconcile(ctx, store, &recFakeSeen{keys: map[string]bool{}}, &recFakeAlarm{},
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if err != nil {
			t.Fatalf("Reconcile() error = %v, want nil", err)
		}
		if res2.Created != 0 {
			t.Errorf("Created = %d, want 0 (recovered source is captured first)", res2.Created)
		}
		if res2.Captured != 2 {
			t.Errorf("Captured = %d, want 2", res2.Captured)
		}
		if store.saveCount != 1 {
			t.Errorf("Save count = %d, want 1", store.saveCount)
		}
	})
}

func TestSrcReconcileFailuresSurface(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	hash := recFakeHash
	boom := errors.New("boom")
	marked := func(keys ...string) SourceMark {
		return SourceMark{Sources: map[string]SourceCapture{
			"a": {At: now, Keys: recFakeHashSet(keys)},
		}}
	}

	t.Run("EnabledBefore error stops before any create", func(t *testing.T) {
		src := &recFakeSource{name: "a", occs: recFakeKeys("old", 2)}
		store := &recFakeStore{enabledErr: boom}
		_, err := Reconcile(ctx, store, &recFakeSeen{keys: map[string]bool{}}, &recFakeAlarm{},
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if !errors.Is(err, boom) || !errors.Is(err, ErrNoSourceMark) {
			t.Fatalf("error = %v, want the EnabledBefore error with ErrNoSourceMark", err)
		}
		if src.created != 0 {
			t.Errorf("Create calls = %d, want 0", src.created)
		}
	})

	t.Run("Load error stops before any create", func(t *testing.T) {
		src := &recFakeSource{name: "a", occs: recFakeKeys("old", 2)}
		store := &recFakeStore{enabledBefore: true, found: true, loadErr: boom}
		_, err := Reconcile(ctx, store, &recFakeSeen{keys: map[string]bool{}}, &recFakeAlarm{},
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if !errors.Is(err, boom) || !errors.Is(err, ErrNoSourceMark) {
			t.Fatalf("error = %v, want the Load error with ErrNoSourceMark", err)
		}
		if src.created != 0 {
			t.Errorf("Create calls = %d, want 0", src.created)
		}
	})

	t.Run("seen lookup error stops the pass", func(t *testing.T) {
		src := &recFakeSource{name: "a", occs: []string{"new-1"}}
		store := &recFakeStore{enabledBefore: true, found: true, mark: marked()}
		_, err := Reconcile(ctx, store, &recFakeSeen{err: boom}, &recFakeAlarm{},
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v, want the seen error", err)
		}
		if src.created != 0 {
			t.Errorf("Create calls = %d, want 0", src.created)
		}
	})

	t.Run("alarm Open error stops before any create", func(t *testing.T) {
		src := &recFakeSource{name: "a", occs: []string{"new-1"}}
		store := &recFakeStore{enabledBefore: true, found: true, mark: marked()}
		_, err := Reconcile(ctx, store, &recFakeSeen{keys: map[string]bool{}}, &recFakeAlarm{openErr: boom},
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v, want the alarm Open error", err)
		}
		if src.created != 0 {
			t.Errorf("Create calls = %d, want 0", src.created)
		}
	})

	t.Run("Create error is returned", func(t *testing.T) {
		src := &recFakeSource{name: "a", occs: []string{"new-1", "new-2"}, createErr: boom}
		store := &recFakeStore{enabledBefore: true, found: true, mark: marked()}
		res, err := Reconcile(ctx, store, &recFakeSeen{keys: map[string]bool{}}, &recFakeAlarm{},
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v, want the Create error", err)
		}
		if res.Created != 0 {
			t.Errorf("Created = %d, want 0", res.Created)
		}
	})

	t.Run("a Create that reports not created is not counted or raised", func(t *testing.T) {
		src := &recFakeSource{name: "a", occs: recFakeKeys("new", 3), notCreated: true}
		store := &recFakeStore{enabledBefore: true, found: true, mark: marked()}
		alarm := &recFakeAlarm{}
		res, err := Reconcile(ctx, store, &recFakeSeen{keys: map[string]bool{}}, alarm,
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if err != nil {
			t.Fatalf("Reconcile() error = %v, want nil", err)
		}
		if res.Created != 0 {
			t.Errorf("Created = %d, want 0", res.Created)
		}
		if len(alarm.raiseCalls) != 0 {
			t.Errorf("Raise calls = %v, want none", alarm.raiseCalls)
		}
	})

	t.Run("exactly the cap creates 50 and raises nothing", func(t *testing.T) {
		src := &recFakeSource{name: "a", occs: recFakeKeys("new", 50)}
		store := &recFakeStore{enabledBefore: true, found: true, mark: marked()}
		alarm := &recFakeAlarm{}
		res, err := Reconcile(ctx, store, &recFakeSeen{keys: map[string]bool{}}, alarm,
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if err != nil {
			t.Fatalf("Reconcile() error = %v, want nil", err)
		}
		if res.Created != 50 {
			t.Errorf("Created = %d, want 50", res.Created)
		}
		if len(alarm.raiseCalls) != 0 {
			t.Errorf("Raise calls = %v, want none with nothing waiting", alarm.raiseCalls)
		}
	})

	t.Run("Raise error is returned at the cap", func(t *testing.T) {
		src := &recFakeSource{name: "a", occs: recFakeKeys("new", 51)}
		store := &recFakeStore{enabledBefore: true, found: true, mark: marked()}
		alarm := &recFakeAlarm{raiseErr: boom}
		_, err := Reconcile(ctx, store, &recFakeSeen{keys: map[string]bool{}}, alarm,
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v, want the Raise error", err)
		}
	})

	t.Run("an empty source is marked so its later occurrences are created", func(t *testing.T) {
		first := &recFakeStore{}
		empty := &recFakeSource{name: "a"}
		if _, err := Reconcile(ctx, first, &recFakeSeen{keys: map[string]bool{}}, &recFakeAlarm{},
			hash, []OccurrenceSource{empty.occurrenceSource()}, now); err != nil {
			t.Fatalf("first Reconcile() error = %v, want nil", err)
		}
		if _, ok := first.lastSaved.Sources["a"]; !ok {
			t.Fatal("empty source has no mark entry after the first pass")
		}

		later := &recFakeStore{enabledBefore: true, found: true, mark: first.lastSaved}
		src := &recFakeSource{name: "a", occs: []string{"new-1"}}
		res, err := Reconcile(ctx, later, &recFakeSeen{keys: map[string]bool{}}, &recFakeAlarm{},
			hash, []OccurrenceSource{src.occurrenceSource()}, now)
		if err != nil {
			t.Fatalf("second Reconcile() error = %v, want nil", err)
		}
		if res.Created != 1 {
			t.Errorf("Created = %d, want 1 (the occurrence is new, not baseline)", res.Created)
		}
	})
}
