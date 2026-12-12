package autonomous

import (
	"errors"
	"testing"
	"time"
)

// Source: docs/datawatch-definitions.md, Automaton Overview: a save from an out-of-date read is refused.
func TestEditPRDFieldsRefusesAStaleRevision(t *testing.T) {
	m, _ := NewManager(t.TempDir(), DefaultConfig(), nil)
	prd, _ := m.CreatePRD("orig", "/p", "claude", "", EffortNormal)
	rev, ok := m.store.PRDRev(prd.ID)
	if !ok {
		t.Fatal("PRDRev: prd not found")
	}

	if _, err := m.EditPRDFieldsIfRev(prd.ID, "", "first spec", "alice", rev); err != nil {
		t.Fatalf("edit at the current revision: %v", err)
	}
	_, err := m.EditPRDFieldsIfRev(prd.ID, "", "second spec from an old read", "bob", rev)
	if !errors.Is(err, ErrPRDStale) {
		t.Fatalf("edit at an old revision: err = %v, want ErrPRDStale", err)
	}
	got, _ := m.store.GetPRD(prd.ID)
	if got.Spec != "first spec" {
		t.Errorf("spec = %q, want the first edit's %q", got.Spec, "first spec")
	}

	current, _ := m.store.PRDRev(prd.ID)
	if _, err := m.EditPRDFieldsIfRev(prd.ID, "", "third spec", "bob", current); err != nil {
		t.Fatalf("edit at the re-read revision: %v", err)
	}
	if _, err := m.EditPRDFieldsIfRev(prd.ID, "", "fourth spec", "bob", 0); err != nil {
		t.Fatalf("edit with revision 0 (no check): %v", err)
	}
	got, _ = m.store.GetPRD(prd.ID)
	if got.Spec != "fourth spec" {
		t.Errorf("spec = %q, want %q", got.Spec, "fourth spec")
	}
}

// Source: docs/datawatch-definitions.md, Automaton Overview: a save from an out-of-date read is refused.
func TestAPIEditPRDFieldsIfRevAnnouncesOnlyASavedEdit(t *testing.T) {
	m, _ := NewManager(t.TempDir(), DefaultConfig(), nil)
	prd, _ := m.CreatePRD("orig", "/p", "claude", "", EffortNormal)
	rev, ok := m.store.PRDRev(prd.ID)
	if !ok {
		t.Fatal("PRDRev: prd not found")
	}
	api := NewAPI(m)
	c := &collector{}
	cancel := m.Subscribe(LifecycleFilter{Kinds: []string{KindPRDUpdated}}, c.add)
	defer cancel()

	if _, err := api.EditPRDFieldsIfRev(prd.ID, "", "first spec", "alice", rev); err != nil {
		t.Fatalf("edit at the current revision: %v", err)
	}
	waitFor(t, "prd.updated for the saved edit", func() bool { return len(c.snapshot()) > 0 })
	if _, err := api.EditPRDFieldsIfRev(prd.ID, "", "second spec from an old read", "bob", rev); !errors.Is(err, ErrPRDStale) {
		t.Fatalf("edit at an old revision: err = %v, want ErrPRDStale", err)
	}
	// Delivery is asynchronous, so a wrong second event needs time to arrive.
	time.Sleep(200 * time.Millisecond)
	if evs := c.snapshot(); len(evs) != 1 || evs[0].PRDID != prd.ID {
		t.Fatalf("want exactly one prd.updated for the saved edit, got %+v", evs)
	}
}
