package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/roles"
	"github.com/dmz006/datawatch/internal/session"
)

type fakeSessions struct{ live, archived []*session.Session }

func (f *fakeSessions) ListSessions() []*session.Session { return f.live }
func (f *fakeSessions) ListArchivedSessions(_ session.SessionFilter, extra func(*session.Session) bool, _ string, _ time.Time, _ int) []*session.Session {
	var out []*session.Session
	for _, s := range f.archived {
		if extra == nil || extra(s) {
			out = append(out, s)
		}
	}
	return out
}

type fakeSchedules struct{ entries []*session.ScheduledCommand }

func (f *fakeSchedules) List(states ...string) []*session.ScheduledCommand {
	var out []*session.ScheduledCommand
	for _, e := range f.entries {
		for _, st := range states {
			if e.State == st {
				out = append(out, e)
			}
		}
	}
	return out
}

type fakeRequests struct {
	bindings []delivery.RoleBinding
	requests []delivery.Request
}

func (f *fakeRequests) Bindings() []delivery.RoleBinding { return f.bindings }
func (f *fakeRequests) Requests(flt delivery.RequestFilter) []delivery.Request {
	var out []delivery.Request
	for _, r := range f.requests {
		if flt.Role == "" || r.Role == flt.Role {
			out = append(out, r)
		}
	}
	return out
}

func roleListWith(t *testing.T, name string, readers ...roles.InUseReader) *roles.List {
	t.Helper()
	l, err := roles.New(filepath.Join(t.TempDir(), "roles.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Add(name, "test role", "worker"); err != nil {
		t.Fatal(err)
	}
	for _, r := range readers {
		l.AddInUseReader(r)
	}
	return l
}

func requireRefused(t *testing.T, l *roles.List, name, holder string) {
	t.Helper()
	err := l.Delete(name)
	if err == nil {
		t.Fatalf("Delete(%q) succeeded while %s", name, holder)
	}
	if !strings.Contains(err.Error(), "in use") {
		t.Fatalf("Delete(%q) refused without saying it is in use: %v", name, err)
	}
}

// Decision 2026-12-03: a role in use cannot be deleted.
func TestDeleteRefusedWhileASessionHoldsTheRole(t *testing.T) {
	src := &fakeSessions{live: []*session.Session{{FullID: "h-ab12", LaunchRole: "reviewer", State: session.StateRunning}}}
	l := roleListWith(t, "reviewer", sessionRoleReader{src: src})
	requireRefused(t, l, "reviewer", "a live session holds it")

	src.live, src.archived = nil, []*session.Session{{FullID: "h-cd34", LaunchRole: "reviewer", State: session.StateComplete}}
	requireRefused(t, l, "reviewer", "a finished session record holds it")

	src.archived = nil
	if err := l.Delete("reviewer"); err != nil {
		t.Fatalf("Delete after the sessions are gone: %v", err)
	}
}

// Decision 2026-12-03: a role in use cannot be deleted.
func TestDeleteRefusedWhileAScheduledStartHoldsTheRole(t *testing.T) {
	src := &fakeSchedules{entries: []*session.ScheduledCommand{{
		ID: "s1", Type: session.SchedTypeSpawn, State: session.SchedPending,
		DeferredSession: &session.DeferredSession{LaunchRole: "reviewer"},
	}}}
	l := roleListWith(t, "reviewer", scheduledStartRoleReader{store: func() scheduleSource { return src }})
	requireRefused(t, l, "reviewer", "a scheduled start holds it")

	src.entries[0].State = session.SchedDone
	if err := l.Delete("reviewer"); err != nil {
		t.Fatalf("Delete after the start fired: %v", err)
	}
}

// Decision 2026-12-03: a role in use cannot be deleted.
func TestDeleteRefusedWhileABindingHoldsTheRole(t *testing.T) {
	src := &fakeRequests{bindings: []delivery.RoleBinding{{
		Role: "reviewer", Scope: delivery.Scope{Kind: delivery.ScopeProject, ID: "p1"}, SessionID: "h-ab12",
	}}}
	l := roleListWith(t, "reviewer", bindingRoleReader{src: src})
	requireRefused(t, l, "reviewer", "a session holds the role")

	src.bindings = nil
	if err := l.Delete("reviewer"); err != nil {
		t.Fatalf("Delete after the role was dropped: %v", err)
	}
}

// Decision 2026-12-03: a role in use cannot be deleted.
func TestDeleteRefusedWhileAnOpenRequestHoldsTheRole(t *testing.T) {
	src := &fakeRequests{requests: []delivery.Request{{ID: "r1", Role: "reviewer", State: delivery.StateWaiting}}}
	l := roleListWith(t, "reviewer", openRequestRoleReader{src: src})
	requireRefused(t, l, "reviewer", "an open request is addressed to it")

	src.requests[0].State = delivery.StateDone
	if err := l.Delete("reviewer"); err != nil {
		t.Fatalf("Delete after the request closed: %v", err)
	}
}

// Requests are made only for built-in role names, so the open request is renamed in the store.
func holdInRealStores(t *testing.T, mgr *session.Manager, role string) (reqs *delivery.Requests, dir string, holders []string) {
	t.Helper()
	if err := mgr.SaveSession(&session.Session{FullID: "h-ab12", LaunchRole: role, State: session.StateComplete}); err != nil {
		t.Fatal(err)
	}
	sched, err := session.NewScheduleStore(filepath.Join(t.TempDir(), "schedule.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetScheduleStore(sched)
	start, err := sched.AddSpawn(session.AddSpawnOptions{Task: "t", LaunchRole: role, RunAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(t.TempDir(), "queue.d")
	reqs, err = delivery.OpenRequests(delivery.RequestOptions{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	scope := delivery.Scope{Kind: delivery.ScopeProject, ID: "p1"}
	v, _, err := reqs.Create(context.Background(), delivery.Caller{Kind: delivery.CallerOperator, Surface: delivery.SurfaceDaemon},
		delivery.CreateInput{Kind: delivery.ReqAsk, Role: delivery.RoleWorker, Scope: scope, Key: "k1",
			Content: delivery.RequestContent{Ask: "look"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reqs.Change(v.ID, func(r *delivery.Request) error { r.Role = delivery.Role(role); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := reqs.PutBinding(delivery.RoleBinding{Role: delivery.Role(role), Scope: scope, SessionID: "h-ab12"}); err != nil {
		t.Fatal(err)
	}
	return reqs, dir, []string{"session h-ab12 (complete)", "scheduled start " + start.ID,
		"role holder h-ab12 (project p1)", "open request " + v.ID}
}

// Decision 2026-12-03: a role in use cannot be deleted; a fresh install with no
// request folder is not blocked by the request store being off.
func TestDeleteRefusedThroughTheWiredStores(t *testing.T) {
	var err error
	roleList, err = wireRoles(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { roleList = nil })
	if _, err := roleList.Add("reviewer", "test role", "worker"); err != nil {
		t.Fatal(err)
	}
	mgr, err := session.NewManager("h", t.TempDir(), "", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	wireRoleReaders(mgr, nil, t.TempDir())
	err = roleList.Delete("reviewer")
	if err == nil || !strings.Contains(err.Error(), "saved requests, which cannot be read while the request store is off") {
		t.Fatalf("Delete with saved request records = %v, want the request-store refusal", err)
	}

	roleList, err = wireRoles(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := roleList.Add("night-watch", "test role", "worker"); err != nil {
		t.Fatal(err)
	}
	wireRoleReaders(mgr, nil, filepath.Join(t.TempDir(), "absent"))
	if err := roleList.Delete("night-watch"); err != nil {
		t.Fatalf("Delete on a fresh install with no request folder = %v, want none", err)
	}

	roleList, err = wireRoles(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := roleList.Add("reviewer", "test role", "worker"); err != nil {
		t.Fatal(err)
	}
	reqs, dir, holders := holdInRealStores(t, mgr, "reviewer")
	wireRoleReaders(mgr, reqs, dir)
	err = roleList.Delete("reviewer")
	if err == nil {
		t.Fatal("Delete succeeded for a role held in every store")
	}
	for _, want := range holders {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not name %q", err.Error(), want)
		}
	}
}

// The real store filters by role, so only a source that does not shows the reader's own check.
type unfilteredRequests struct{ fakeRequests }

func (f *unfilteredRequests) Requests(delivery.RequestFilter) []delivery.Request { return f.requests }

// Decision 2026-12-03: a role in use cannot be deleted. Source: one holder of another
// role must not block this role's delete.
func TestDeleteAllowedWhileOnlyAnotherRoleIsHeld(t *testing.T) {
	loose := &unfilteredRequests{fakeRequests{requests: []delivery.Request{{ID: "r1", Role: "planner", State: delivery.StateWaiting}}}}
	if got := (openRequestRoleReader{src: loose}).HoldersOf("reviewer"); len(got) != 0 {
		t.Errorf("holders of reviewer = %v while only planner has a request", got)
	}

	var err error
	roleList, err = wireRoles(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { roleList = nil })
	if _, err := roleList.Add("reviewer", "test role", "worker"); err != nil {
		t.Fatal(err)
	}
	mgr, err := session.NewManager("h", t.TempDir(), "", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	reqs, dir, _ := holdInRealStores(t, mgr, "planner")
	wireRoleReaders(mgr, reqs, dir)
	if err := roleList.Delete("reviewer"); err != nil {
		t.Fatalf("Delete(reviewer) while only planner is held = %v, want none", err)
	}
}

// Decision 2026-12-03: a role in use cannot be deleted; the refusal says what holds it.
func TestDeleteRefusalNamesTheHolder(t *testing.T) {
	var live []*session.Session
	for _, id := range []string{"h-0001", "h-0002", "h-0003", "h-0004", "h-0005", "h-0006", "h-0007"} {
		live = append(live, &session.Session{FullID: id, LaunchRole: "reviewer", State: session.StateRunning})
	}
	src := &fakeSessions{live: live}
	reqs := &fakeRequests{requests: []delivery.Request{{ID: "r9", Role: "reviewer", State: delivery.StateAccepted}}}
	l := roleListWith(t, "reviewer", sessionRoleReader{src: src}, openRequestRoleReader{src: reqs})

	err := l.Delete("reviewer")
	if err == nil {
		t.Fatal("Delete succeeded for a role in use")
	}
	for _, want := range []string{"session h-0001 (running)", "h-0005", "and 2 more", "open request r9"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not contain %q", err.Error(), want)
		}
	}
	if strings.Contains(err.Error(), "h-0006") {
		t.Errorf("refusal lists more than five sessions: %q", err.Error())
	}
}
