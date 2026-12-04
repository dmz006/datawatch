package reqsource

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/dmz006/datawatch/internal/acceptance"
	"github.com/dmz006/datawatch/internal/delivery"
)

type startFake struct {
	mu       sync.Mutex
	facts    acceptance.SupervisorFacts
	def      HolderDefinition
	count    int
	limit    int
	factsErr error
	countErr error
	addErr   error
	launch   error
	give     error
	hold     chan struct{}

	order    []string
	notes    []string
	gotDef   HolderDefinition
	gotGiven string
	ctxErr   error
}

func startFakeNew() *startFake {
	return &startFake{
		facts: acceptance.SupervisorFacts{Defined: true},
		def:   HolderDefinition{Family: "claude-code", Model: "model-from-definition"},
		limit: 3,
	}
}

func (f *startFake) log(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.order = append(f.order, s)
}

func (f *startFake) HolderFacts(context.Context, delivery.Scope) (acceptance.SupervisorFacts, HolderDefinition, error) {
	return f.facts, f.def, f.factsErr
}

func (f *startFake) Count(context.Context, delivery.Scope) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.count, f.countErr
}

func (f *startFake) Add(_ context.Context, sc delivery.Scope) error {
	if f.addErr != nil {
		return f.addErr
	}
	f.log("count " + sc.ID)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count++
	return nil
}

func (f *startFake) starter() *HolderStart {
	return NewHolderStart(HolderStartDeps{
		Facts:     f,
		Starts:    f,
		MaxStarts: func() int { return f.limit },
		Launch: func(ctx context.Context, sc delivery.Scope, d HolderDefinition) (string, error) {
			f.log("launch " + sc.ID)
			if f.hold != nil {
				<-f.hold
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			f.gotDef, f.ctxErr = d, ctx.Err()
			return "s-new", f.launch
		},
		GiveRole: func(_ context.Context, sc delivery.Scope, sessionID string) error {
			f.log("give " + sc.ID)
			f.mu.Lock()
			defer f.mu.Unlock()
			f.gotGiven = sessionID
			return f.give
		},
		Note: func(_ delivery.Scope, reason string) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.notes = append(f.notes, reason)
		},
	})
}

func (f *startFake) events(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, e := range f.order {
		if strings.HasPrefix(e, prefix) {
			n++
		}
	}
	return n
}

var startFakeScope = delivery.Scope{Kind: delivery.ScopeProject, ID: "p-1"}

// job5-decisions.md choice 3 and part D5-S01 "Required" and "Test".
func TestSrcHolderStartOnlyWhenEveryConditionHolds(t *testing.T) {
	ctx := context.Background()
	call := func(s *HolderStart) (bool, error) {
		return s.StartHolder(ctx, delivery.RoleSupervisor, startFakeScope)
	}

	t.Run("all true: counted, launched, then given the role", func(t *testing.T) {
		f := startFakeNew()
		s := f.starter()
		started, err := call(s)
		s.Wait()
		if !started || err != nil {
			t.Fatalf("started=%v err=%v", started, err)
		}
		if want := []string{"count p-1", "launch p-1", "give p-1"}; !reflect.DeepEqual(f.order, want) {
			t.Fatalf("order %v, want %v", f.order, want)
		}
		if f.gotDef != f.def || f.gotGiven != "s-new" || len(f.notes) != 0 {
			t.Fatalf("definition %+v given %q notes %v", f.gotDef, f.gotGiven, f.notes)
		}
	})

	// A nil list panics in RouteGaps if a Holder reaches it.
	t.Run("holder, in progress and starts are not taken from the facts reader", func(t *testing.T) {
		f := startFakeNew()
		f.facts.Holder, f.facts.StartInProgress, f.facts.Starts = "s-old", true, 99
		s := f.starter()
		started, err := call(s)
		s.Wait()
		if !started || err != nil || f.events("launch") != 1 {
			t.Fatalf("started=%v err=%v order %v", started, err, f.order)
		}
	})

	for name, c := range map[string]struct {
		spoil  func(*startFake)
		reason string
	}{
		"not defined":       {func(f *startFake) { f.facts.Defined = false }, "no supervisor set up"},
		"global pause":      {func(f *startFake) { f.facts.GlobalPause = true }, "datawatch is paused"},
		"project paused":    {func(f *startFake) { f.facts.ProjectPause = true }, "the project is paused"},
		"supervisor paused": {func(f *startFake) { f.facts.SupervisorPaused = true }, "the supervisor is paused"},
		"spending hold":     {func(f *startFake) { f.facts.SpendingHold = true }, "spending hold"},
		"limit reached":     {func(f *startFake) { f.count = f.limit }, "limit of 3 supervisor starts"},
		"unproven family":   {func(f *startFake) { f.def.Family = "opencode" }, "no proven take"},
	} {
		t.Run(name+": no start", func(t *testing.T) {
			f := startFakeNew()
			c.spoil(f)
			s := f.starter()
			started, err := call(s)
			s.Wait()
			if started || err != nil || len(f.order) != 0 {
				t.Fatalf("started=%v err=%v order %v", started, err, f.order)
			}
			if len(f.notes) != 1 || !strings.Contains(f.notes[0], c.reason) {
				t.Fatalf("notes %v, want %q", f.notes, c.reason)
			}
		})
	}

	boom := errors.New("boom")
	for name, c := range map[string]struct {
		spoil func(*startFake)
		mend  func(*startFake)
		want  error
	}{
		"facts unreadable":   {func(f *startFake) { f.factsErr = boom }, func(f *startFake) { f.factsErr = nil }, boom},
		"counter unreadable": {func(f *startFake) { f.countErr = boom }, func(f *startFake) { f.countErr = nil }, boom},
		"counter unsaved":    {func(f *startFake) { f.addErr = boom }, func(f *startFake) { f.addErr = nil }, boom},
		"no limit passed in": {func(f *startFake) { f.limit = 0 }, func(f *startFake) { f.limit = 1 }, ErrNoStartLimit},
	} {
		t.Run(name+": no start, and a later pass may start", func(t *testing.T) {
			f := startFakeNew()
			c.spoil(f)
			s := f.starter()
			started, err := call(s)
			s.Wait()
			if started || !errors.Is(err, c.want) || len(f.order) != 0 || len(f.notes) != 1 {
				t.Fatalf("started=%v err=%v order %v notes %v", started, err, f.order, f.notes)
			}
			c.mend(f)
			started, err = call(s)
			s.Wait()
			if !started || err != nil || f.events("launch") != 1 {
				t.Fatalf("after mending: started=%v err=%v order %v", started, err, f.order)
			}
		})
	}

	t.Run("only a project's supervisor role", func(t *testing.T) {
		f := startFakeNew()
		s := f.starter()
		for _, c := range []struct {
			role  delivery.Role
			scope delivery.Scope
		}{
			{delivery.RoleSession, startFakeScope},
			{delivery.RoleSupervisor, delivery.Scope{Kind: delivery.ScopeHost, ID: "h-1"}},
		} {
			if started, err := s.StartHolder(ctx, c.role, c.scope); started || err != nil {
				t.Fatalf("%v %v: started=%v err=%v", c.role, c.scope, started, err)
			}
		}
		s.Wait()
		if len(f.order) != 0 {
			t.Fatalf("order %v", f.order)
		}
	})

	t.Run("one start per project at a time, detached from the caller", func(t *testing.T) {
		f := startFakeNew()
		f.hold = make(chan struct{})
		s := f.starter()
		cctx, cancel := context.WithCancel(ctx)
		first, err := s.StartHolder(cctx, delivery.RoleSupervisor, startFakeScope)
		cancel()
		if !first || err != nil {
			t.Fatalf("first: started=%v err=%v", first, err)
		}
		if second, err := call(s); second || err != nil {
			t.Fatalf("second: started=%v err=%v", second, err)
		}
		if third, err := call(s); third || err != nil {
			t.Fatalf("third: started=%v err=%v", third, err)
		}
		other := delivery.Scope{Kind: delivery.ScopeProject, ID: "p-2"}
		if ok, err := s.StartHolder(ctx, delivery.RoleSupervisor, other); !ok || err != nil {
			t.Fatalf("other project: started=%v err=%v", ok, err)
		}
		close(f.hold)
		s.Wait()
		if f.events("launch p-1") != 1 || f.events("count p-1") != 1 || f.events("give p-1") != 1 {
			t.Fatalf("order %v", f.order)
		}
		if f.ctxErr != nil {
			t.Fatalf("launch saw the caller's cancel: %v", f.ctxErr)
		}
		if again, err := call(s); !again || err != nil {
			t.Fatalf("after the first ended: started=%v err=%v", again, err)
		}
		s.Wait()
	})

	t.Run("a failed launch gives no role", func(t *testing.T) {
		f := startFakeNew()
		f.launch = boom
		s := f.starter()
		_, _ = call(s)
		s.Wait()
		if f.events("give") != 0 || f.count != 1 || len(f.notes) != 1 || !strings.Contains(f.notes[0], "launch failed") {
			t.Fatalf("order %v count %d notes %v", f.order, f.count, f.notes)
		}
	})

	t.Run("a role that cannot be given is noted with the session", func(t *testing.T) {
		f := startFakeNew()
		f.give = boom
		s := f.starter()
		_, _ = call(s)
		s.Wait()
		if len(f.notes) != 1 || !strings.Contains(f.notes[0], "s-new") || !strings.Contains(f.notes[0], "not given the role") {
			t.Fatalf("notes %v", f.notes)
		}
	})
}
