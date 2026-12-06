package roles

import (
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeReader struct{ holders atomic.Value }

func (f *fakeReader) HoldersOf(role string) []string {
	h, _ := f.holders.Load().([]string)
	return h
}

func newTestList(t *testing.T) (*List, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "roles.json")
	l, err := New(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	return l, path
}

// Decision 2026-12-03 (one role list in core): the built-ins include doer and watcher.
func TestBuiltInsAreListed(t *testing.T) {
	l, _ := newTestList(t)
	want := []string{"worker", "verifier", "planner", "judge", "supervisor", "doer", "watcher"}
	all := l.All()
	if len(all) != len(want) {
		t.Fatalf("got %d roles, want %d", len(all), len(want))
	}
	for i, n := range want {
		if all[i].Name != n || !all[i].BuiltIn {
			t.Fatalf("role %d is %+v, want built-in %s", i, all[i], n)
		}
	}
}

// Decision 2026-12-03 (one role list in core): the operator's own roles are listed after the built-ins and kept across a restart.
func TestOwnRoleSurvivesRestart(t *testing.T) {
	l, path := newTestList(t)
	added, err := l.Add("night-shift", "runs at night", "worker")
	if err != nil {
		t.Fatal(err)
	}
	again, err := New(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := again.Get("night-shift")
	if !ok || got.ID != added.ID || got.Base != "worker" || got.BuiltIn {
		t.Fatalf("after restart got %+v ok=%v, want %+v", got, ok, added)
	}
	all := again.All()
	if last := all[len(all)-1]; last.Name != "night-shift" {
		t.Fatalf("operator role should come after the built-ins, last is %+v", last)
	}
}

// Decision 2026-12-03 (one role list in core): an unknown base, a duplicate or a reserved name is refused.
func TestAddRefusesUnknownBaseDuplicateAndReservedName(t *testing.T) {
	l, _ := newTestList(t)
	if _, err := l.Add("night-shift", "", "worker"); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ name, base, reason string }{
		{"other", "nobody", "not a built-in"},
		{"night-shift", "worker", "already exists"},
		{"doer", "worker", "reserved"},
		{"session", "worker", "reserved"},
		{"interactive", "worker", "reserved"},
		{"operator", "worker", "reserved"},
		{"", "worker", "empty"},
		{"Bad_Name", "worker", "lower case"},
	}
	for _, c := range cases {
		_, err := l.Add(c.name, "", c.base)
		if err == nil || !strings.Contains(err.Error(), c.reason) {
			t.Errorf("Add(%q, %q) error %v, want it to say %q", c.name, c.base, err, c.reason)
		}
	}
}

// Decision 2026-12-03 (one role list in core): a built-in role is never deleted or edited.
func TestBuiltInCannotBeDeletedOrEdited(t *testing.T) {
	l, _ := newTestList(t)
	if err := l.Delete("worker"); err == nil || !strings.Contains(err.Error(), "built in") {
		t.Errorf("Delete(worker) error %v, want built in", err)
	}
	if _, err := l.Edit("worker", "changed", "judge"); err == nil || !strings.Contains(err.Error(), "built in") {
		t.Errorf("Edit(worker) error %v, want built in", err)
	}
}

// Decision 2026-12-03 (can't delete if it's in use): a role a reader reports as held stays until the holder lets go.
func TestDeleteRefusedWhileAReaderHoldsTheRole(t *testing.T) {
	l, path := newTestList(t)
	if _, err := l.Add("night-shift", "", "worker"); err != nil {
		t.Fatal(err)
	}
	fake := &fakeReader{}
	fake.holders.Store([]string{"a live session s1"})
	l.AddInUseReader(fake)
	err := l.Delete("night-shift")
	if err == nil || !strings.Contains(err.Error(), "a live session s1") {
		t.Fatalf("Delete error %v, want it to name the holder", err)
	}
	if _, ok := l.Get("night-shift"); !ok {
		t.Fatal("the role is gone although it was refused")
	}
	fake.holders.Store([]string(nil))
	if err := l.Delete("night-shift"); err != nil {
		t.Fatalf("Delete after release: %v", err)
	}
	again, err := New(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Get("night-shift"); ok {
		t.Fatal("the deleted role came back after a restart")
	}
}

// Decision 2026-12-03 (can't delete if it's in use): a start that holds the role lock keeps it from being deleted between the check and the record.
func TestHoldBlocksDeleteUntilReleased(t *testing.T) {
	l, _ := newTestList(t)
	if _, err := l.Add("night-shift", "", "worker"); err != nil {
		t.Fatal(err)
	}
	release, err := l.Hold("night-shift")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- l.Delete("night-shift") }()
	select {
	case err := <-done:
		t.Fatalf("Delete finished while the role was held: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if _, ok := l.Get("night-shift"); !ok {
		t.Fatal("the role vanished while it was held")
	}
	release()
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Delete after release: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Delete did not finish after the hold was released")
	}
	if _, err := l.Hold("night-shift"); err == nil {
		t.Fatal("Hold on a deleted role should fail")
	}
}
