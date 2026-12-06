package autonomous

import (
	"errors"
	"testing"
)

// Automaton records are saved safely: a spec edit made from an old read is refused (feature 03-F046, the finding of card B4-23); source docs/datawatch-definitions.md (no edit how-to exists).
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
