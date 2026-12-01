package reqsource

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

type recFakeTrace struct {
	log   []string
	wrong []string
}

type recFakeCtxKey struct{}

func (tr *recFakeTrace) note(ctx context.Context, step string) {
	tr.log = append(tr.log, step)
	if ctx.Value(recFakeCtxKey{}) != "mine" {
		tr.wrong = append(tr.wrong, step)
	}
}

type recFakeTracedStore struct {
	*recFakeStore
	tr *recFakeTrace
}

func (s recFakeTracedStore) Save(m SourceMark) error {
	s.tr.log = append(s.tr.log, "save")
	return s.recFakeStore.Save(m)
}

type recFakeTracedSeen struct {
	tr    *recFakeTrace
	have  map[string]bool
	errOn string
	err   error
}

func (s recFakeTracedSeen) Has(ctx context.Context, key string) (bool, error) {
	s.tr.note(ctx, "has "+key)
	if key == s.errOn {
		return false, s.err
	}
	return s.have[key], nil
}

type recFakeTracedAlarm struct {
	tr *recFakeTrace
	*recFakeAlarm
}

func (a recFakeTracedAlarm) Open() (bool, error) {
	a.tr.log = append(a.tr.log, "open")
	return a.recFakeAlarm.Open()
}

type recFakePlain struct {
	tr         *recFakeTrace
	name       string
	keys       []string
	listErr    error
	failOn     string
	createErr  error
	notCreated map[string]bool
}

func (p recFakePlain) source() OccurrenceSource {
	return OccurrenceSource{Name: p.name, List: func(ctx context.Context) ([]SourceOccurrence, error) {
		p.tr.note(ctx, "list "+p.name)
		var out []SourceOccurrence
		for _, key := range p.keys {
			out = append(out, SourceOccurrence{Key: key, Create: func(ctx context.Context) (bool, error) {
				p.tr.note(ctx, "create "+key)
				if key == p.failOn {
					return false, p.createErr
				}
				return !p.notCreated[key], nil
			}})
		}
		return out, p.listErr
	}}
}

func recFakeRun(store SourceMarkStore, seen ReconcileSeen, alarm ReconcileAlarm, at time.Time, plain ...recFakePlain) (ReconcileResult, error) {
	var sources []OccurrenceSource
	for _, p := range plain {
		sources = append(sources, p.source())
	}
	ctx := context.WithValue(context.Background(), recFakeCtxKey{}, "mine")
	return Reconcile(ctx, store, seen, alarm, recFakeHash, sources, at)
}

func recFakeMarked(sources map[string][]string) *recFakeStore {
	m := SourceMark{Sources: map[string]SourceCapture{}}
	for name, keys := range sources {
		m.Sources[name] = SourceCapture{Keys: recFakeHashSet(keys)}
	}
	return &recFakeStore{enabledBefore: true, found: true, mark: m}
}

func TestSrcReconcileOrderContextAndSavedMark(t *testing.T) {
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	earlier := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tr := &recFakeTrace{}
	store := &recFakeStore{enabledBefore: true, found: true, mark: SourceMark{Sources: map[string]SourceCapture{
		"a": {At: earlier, Keys: map[string]bool{"h:old": true}},
		"b": {At: earlier, Keys: map[string]bool{"h:other": true}},
	}}}
	res, err := recFakeRun(recFakeTracedStore{store, tr}, recFakeTracedSeen{tr: tr, have: map[string]bool{"seen": true}},
		recFakeTracedAlarm{tr, &recFakeAlarm{}}, at,
		recFakePlain{tr: tr, name: "a", keys: []string{"old", "seen", "other", "n1"}},
		recFakePlain{tr: tr, name: "b", keys: []string{"old", "n2"}},
		recFakePlain{tr: tr, name: "fresh", keys: []string{"f1", "f2"}},
		recFakePlain{tr: tr, name: "empty"},
	)
	if err != nil {
		t.Fatalf("error = %#v, want nil", err)
	}
	if want := (ReconcileResult{Created: 4, Captured: 2}); res != want {
		t.Fatalf("result = %+v, want %+v", res, want)
	}
	wantLog := []string{"list a", "list b", "list fresh", "list empty", "save",
		"has seen", "has other", "has n1", "has old", "has n2", "open",
		"create other", "create n1", "create old", "create n2"}
	if !reflect.DeepEqual(tr.log, wantLog) {
		t.Fatalf("steps = %v, want %v", tr.log, wantLog)
	}
	if len(tr.wrong) != 0 {
		t.Fatalf("steps without the caller's context: %v", tr.wrong)
	}
	wantMark := SourceMark{Sources: map[string]SourceCapture{
		"a":     {At: earlier, Keys: map[string]bool{"h:old": true}},
		"b":     {At: earlier, Keys: map[string]bool{"h:other": true}},
		"fresh": {At: at, Keys: map[string]bool{"h:f1": true, "h:f2": true}},
		"empty": {At: at, Keys: map[string]bool{}},
	}}
	if !reflect.DeepEqual(store.lastSaved, wantMark) {
		t.Fatalf("saved mark = %+v, want %+v", store.lastSaved, wantMark)
	}
}

func TestSrcReconcileSaveFailureCreatesNothingElsewhere(t *testing.T) {
	tr := &recFakeTrace{}
	down, saveErr := errors.New("down"), errors.New("no disk")
	store := recFakeMarked(map[string][]string{"a": nil})
	store.saveErr = saveErr
	_, err := recFakeRun(recFakeTracedStore{store, tr}, recFakeTracedSeen{tr: tr}, &recFakeAlarm{}, time.Now(),
		recFakePlain{tr: tr, name: "a", keys: []string{"n1"}},
		recFakePlain{tr: tr, name: "broken", listErr: down},
		recFakePlain{tr: tr, name: "fresh", keys: []string{"f1"}},
	)
	if !errors.Is(err, saveErr) || !errors.Is(err, down) || errors.Is(err, ErrNoSourceMark) {
		t.Fatalf("error = %v, want the Save and List errors", err)
	}
	wantLog := []string{"list a", "list broken", "list fresh", "save"}
	if !reflect.DeepEqual(tr.log, wantLog) {
		t.Fatalf("steps = %v, want %v", tr.log, wantLog)
	}
}

func TestSrcReconcileListFailuresAreKeptOnEveryPath(t *testing.T) {
	boom, down1, down2 := errors.New("boom"), errors.New("down one"), errors.New("down two")
	const lists = "source x: down one\nsource y: down two"
	paths := []struct {
		name    string
		keys    []string
		seen    recFakeTracedSeen
		alarm   recFakeAlarm
		failOn  string
		want    ReconcileResult
		wantErr string
		wantLog string
	}{
		{name: "nothing pending", want: ReconcileResult{}, wantErr: lists, wantLog: ""},
		{name: "created", keys: []string{"n1"}, want: ReconcileResult{Created: 1}, wantErr: lists, wantLog: "has n1,open,create n1"},
		{name: "alarm open", keys: []string{"n1", "n2"}, alarm: recFakeAlarm{open: true},
			want: ReconcileResult{Waiting: 2}, wantErr: lists, wantLog: "has n1,has n2,open"},
		{name: "seen error", keys: []string{"n1", "n2", "n3"}, seen: recFakeTracedSeen{errOn: "n2", err: boom},
			wantErr: lists + "\nboom", wantLog: "has n1,has n2"},
		{name: "open error", keys: []string{"n1"}, alarm: recFakeAlarm{openErr: boom},
			wantErr: lists + "\nboom", wantLog: "has n1,open"},
		{name: "create error", keys: []string{"n1", "n2", "n3"}, failOn: "n2",
			want: ReconcileResult{Created: 1}, wantErr: lists + "\nboom", wantLog: "has n1,has n2,has n3,open,create n1,create n2"},
	}
	for _, p := range paths {
		t.Run(p.name, func(t *testing.T) {
			tr := &recFakeTrace{}
			p.seen.tr = tr
			res, err := recFakeRun(recFakeMarked(map[string][]string{"a": nil}), p.seen, recFakeTracedAlarm{tr, &p.alarm}, time.Now(),
				recFakePlain{tr: tr, name: "x", listErr: down1},
				recFakePlain{tr: tr, name: "y", keys: []string{"unlisted"}, listErr: down2},
				recFakePlain{tr: tr, name: "a", keys: p.keys, failOn: p.failOn, createErr: boom},
			)
			if err == nil || err.Error() != p.wantErr {
				t.Fatalf("error = %v, want %q", err, p.wantErr)
			}
			if !errors.Is(err, down1) || !errors.Is(err, down2) {
				t.Fatalf("error does not wrap the List errors: %v", err)
			}
			if res != p.want {
				t.Fatalf("result = %+v, want %+v", res, p.want)
			}
			if got := strings.Join(tr.log[3:], ","); got != p.wantLog {
				t.Fatalf("steps = %q, want %q", got, p.wantLog)
			}
		})
	}
}

func TestSrcReconcileNoPendingWorkLeavesTheAlarmAlone(t *testing.T) {
	tr := &recFakeTrace{}
	res, err := recFakeRun(recFakeMarked(map[string][]string{"a": {"old"}}), recFakeTracedSeen{tr: tr},
		recFakeTracedAlarm{tr, &recFakeAlarm{openErr: errors.New("boom")}}, time.Now(),
		recFakePlain{tr: tr, name: "a", keys: []string{"old"}})
	if err != nil || res != (ReconcileResult{}) {
		t.Fatalf("result = %+v, error = %v, want zero and nil", res, err)
	}
	if want := []string{"list a"}; !reflect.DeepEqual(tr.log, want) {
		t.Fatalf("steps = %v, want %v", tr.log, want)
	}
}

func TestSrcReconcileCapCountsOnlyCreated(t *testing.T) {
	keys := recFakeKeys("n", 60)
	for _, tc := range []struct {
		name       string
		notCreated []string
		raiseErr   error
		want       ReconcileResult
		raised     []int
		lastCreate string
	}{
		{name: "sixty", want: ReconcileResult{Created: 50, Waiting: 10}, raised: []int{10}, lastCreate: "create n-49"},
		{name: "two not created", notCreated: []string{"n-0", "n-1"},
			want: ReconcileResult{Created: 50, Waiting: 8}, raised: []int{8}, lastCreate: "create n-51"},
		{name: "raise fails", raiseErr: errors.New("boom"),
			want: ReconcileResult{Created: 50}, raised: []int{10}, lastCreate: "create n-49"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := &recFakeTrace{}
			skip := map[string]bool{}
			for _, k := range tc.notCreated {
				skip[k] = true
			}
			alarm := &recFakeAlarm{raiseErr: tc.raiseErr}
			res, err := recFakeRun(recFakeMarked(map[string][]string{"a": nil}), recFakeTracedSeen{tr: tr}, alarm, time.Now(),
				recFakePlain{tr: tr, name: "a", keys: keys, notCreated: skip})
			if !errors.Is(err, tc.raiseErr) {
				t.Fatalf("error = %v, want %v", err, tc.raiseErr)
			}
			if res != tc.want || !reflect.DeepEqual(alarm.raiseCalls, tc.raised) {
				t.Fatalf("result = %+v raised %v, want %+v raised %v", res, alarm.raiseCalls, tc.want, tc.raised)
			}
			if last := tr.log[len(tr.log)-1]; last != tc.lastCreate {
				t.Fatalf("last step = %q, want %q", last, tc.lastCreate)
			}
		})
	}
}

func TestSrcReconcileMarkProblemsStopBeforeAnything(t *testing.T) {
	const text = "the start mark of the request sources is missing or unreadable; nothing is created"
	boom := errors.New("boom")
	for _, tc := range []struct {
		name    string
		store   recFakeStore
		wantErr string
	}{
		{"enabled lookup fails", recFakeStore{enabledErr: boom}, text + "\nboom"},
		{"load fails", recFakeStore{loadErr: boom}, text + "\nboom"},
		{"mark lost", recFakeStore{enabledBefore: true}, text},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := &recFakeTrace{}
			res, err := recFakeRun(recFakeTracedStore{&tc.store, tr}, recFakeTracedSeen{tr: tr}, &recFakeAlarm{}, time.Now(),
				recFakePlain{tr: tr, name: "a", keys: []string{"n1"}})
			if err == nil || err.Error() != tc.wantErr || !errors.Is(err, ErrNoSourceMark) {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
			if res != (ReconcileResult{}) || len(tr.log) != 0 {
				t.Fatalf("result = %+v, steps = %v, want nothing", res, tr.log)
			}
		})
	}
}

func TestSrcReconcileFirstMarkWithoutEnabledFlag(t *testing.T) {
	tr := &recFakeTrace{}
	store := recFakeMarked(map[string][]string{"a": nil})
	store.enabledBefore = false
	res, err := recFakeRun(store, recFakeTracedSeen{tr: tr}, &recFakeAlarm{}, time.Now(),
		recFakePlain{tr: tr, name: "a", keys: []string{"n1"}})
	if err != nil || res != (ReconcileResult{Created: 1}) {
		t.Fatalf("result = %+v, error = %v, want one created", res, err)
	}
}

// Pins the current count; whether a key listed twice counts twice is not settled.
func TestSrcReconcileCapturedCountsListedKeys(t *testing.T) {
	tr := &recFakeTrace{}
	res, err := recFakeRun(&recFakeStore{}, recFakeTracedSeen{tr: tr}, &recFakeAlarm{}, time.Now(),
		recFakePlain{tr: tr, name: "a", keys: []string{"k", "k"}})
	if err != nil || res != (ReconcileResult{Captured: 2}) {
		t.Fatalf("result = %+v, error = %v", res, err)
	}
}

func TestSrcReconcileSavedMarkFieldNames(t *testing.T) {
	data, err := json.Marshal(SourceMark{Sources: map[string]SourceCapture{
		"a": {At: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC), Keys: map[string]bool{"h": true}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"sources":{"a":{"at":"2026-03-04T05:06:07Z","keys":{"h":true}}}}`; string(data) != want {
		t.Fatalf("saved form = %s, want %s", data, want)
	}
}
