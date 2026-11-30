package planrecords

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/statuslog"
)

// openHistoryStore returns a fresh store with a fresh on-disk status history
// log attached, and that log.
func openHistoryStore(t *testing.T) (*Store, *statuslog.Log) {
	t.Helper()
	root := t.TempDir()
	lg, err := statuslog.Open(filepath.Join(root, "plan-history.jsonl"), nil)
	if err != nil {
		t.Fatalf("statuslog.Open: %v", err)
	}
	t.Cleanup(func() { _ = lg.Close() })
	st, err := Open(filepath.Join(root, "store"), nil)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	st.SetStatusLog(lg)
	return st, lg
}

func historyOf(t *testing.T, lg *statuslog.Log, id string) []statuslog.Entry {
	t.Helper()
	entries, err := lg.History(statuslog.LevelPlan, id, 0, 0)
	if err != nil {
		t.Fatalf("History(%q): %v", id, err)
	}
	return entries
}

// TestPlanOrderChangeLogged proves that creating a plan and changing its
// place in the plan list (and in a release plan's themes) each append one
// entry to the attached status history log.
func TestPlanOrderChangeLogged(t *testing.T) {
	st, lg := openHistoryStore(t)

	a, err := st.Create(Record{Kind: KindPlan, Project: "demo", Title: "alpha"})
	if err != nil {
		t.Fatalf("Create alpha: %v", err)
	}
	b, err := st.Create(Record{Kind: KindPlan, Project: "demo", Title: "beta"})
	if err != nil {
		t.Fatalf("Create beta: %v", err)
	}

	if err := st.ReorderPlans([]string{b.ID, a.ID}); err != nil {
		t.Fatalf("ReorderPlans: %v", err)
	}

	for _, rec := range []Record{a, b} {
		entries := historyOf(t, lg, rec.ID)
		if len(entries) != 2 {
			t.Fatalf("plan %q: got %d history entries, want created + order", rec.ID, len(entries))
		}
		if entries[0].Type != statuslog.TypeCreated || entries[0].ObjectID != rec.ID {
			t.Errorf("plan %q: first entry = %+v, want a created entry for %q", rec.ID, entries[0], rec.ID)
		}
		if entries[1].Type != statuslog.TypeOrder || entries[1].Level != statuslog.LevelPlan || entries[1].ObjectID != rec.ID {
			t.Errorf("plan %q: second entry = %+v, want an order entry", rec.ID, entries[1])
		}
	}

	// A release plan's themes are one of the three ordered lists too.
	r, err := st.Create(Record{Kind: KindPlan, Project: "demo", PlanKind: PlanKindRelease, Release: "v9.120", Title: "release"})
	if err != nil {
		t.Fatalf("Create release: %v", err)
	}
	if _, _, err := st.CreateTheme(r.ID, "one"); err != nil {
		t.Fatalf("CreateTheme one: %v", err)
	}
	plan, t2, err := st.CreateTheme(r.ID, "two")
	if err != nil {
		t.Fatalf("CreateTheme two: %v", err)
	}
	if len(plan.Themes) != 2 {
		t.Fatalf("release plan: want two themes, got %d", len(plan.Themes))
	}
	t1 := plan.Themes[0].ID
	if _, err := st.ReorderThemes(r.ID, []string{t2.ID, t1}); err != nil {
		t.Fatalf("ReorderThemes: %v", err)
	}

	entries := historyOf(t, lg, r.ID)
	if len(entries) != 2 {
		t.Fatalf("release plan %q: got %d history entries, want created + order", r.ID, len(entries))
	}
	if entries[1].Type != statuslog.TypeOrder {
		t.Errorf("release plan %q: second entry = %+v, want an order entry", r.ID, entries[1])
	}
}

// TestUnchangedSaveAddsNoEntry proves that a save that changes no state and
// no order appends nothing to the attached status history log.
func TestUnchangedSaveAddsNoEntry(t *testing.T) {
	st, lg := openHistoryStore(t)

	rec, err := st.Create(Record{Kind: KindPlan, Project: "demo", Title: "hold"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := len(historyOf(t, lg, rec.ID)); got != 1 {
		t.Fatalf("after create, want exactly one history entry (created), got %d", got)
	}

	// A patch that changes nothing re-saves nothing.
	state := rec.State
	if _, err := st.Update(rec.ID, Patch{State: &state}); err != nil {
		t.Fatalf("Update with the unchanged state: %v", err)
	}
	// A reorder request that already matches the current order.
	if err := st.ReorderPlans([]string{rec.ID}); err != nil {
		t.Fatalf("ReorderPlans with the current order: %v", err)
	}

	if got := len(historyOf(t, lg, rec.ID)); got != 1 {
		t.Fatalf("unchanged saves added %d history entries, want 0", got-1)
	}
}

// TestPlanRemovalLogged proves that archiving a plan (removing it from the
// lists) appends one removed entry, and that restoring it appends none.
func TestPlanRemovalLogged(t *testing.T) {
	st, lg := openHistoryStore(t)

	rec, err := st.Create(Record{Kind: KindPlan, Project: "demo", Title: "faded"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := st.Archive(rec.ID, "superseded", ""); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	entries := historyOf(t, lg, rec.ID)
	if len(entries) != 2 {
		t.Fatalf("after archive, got %d history entries, want created + removed", len(entries))
	}
	if entries[1].Type != statuslog.TypeRemoved {
		t.Errorf("second entry = %+v, want a removed entry", entries[1])
	}
	if _, err := st.Restore(rec.ID, ""); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := len(historyOf(t, lg, rec.ID)); got != 2 {
		t.Fatalf("restore added %d history entries, want 0", got-2)
	}
}

type failingSealer struct{}

func (failingSealer) Seal([]byte) (string, error) { return "", errors.New("sealed off") }
func (failingSealer) Open(string) ([]byte, error) { return nil, errors.New("sealed off") }

// TestFailedSaveAddsNoEntry proves that a save that fails appends nothing to
// the attached status history log.
func TestFailedSaveAddsNoEntry(t *testing.T) {
	root := t.TempDir()
	lg, err := statuslog.Open(filepath.Join(root, "plan-history.jsonl"), nil)
	if err != nil {
		t.Fatalf("statuslog.Open: %v", err)
	}
	t.Cleanup(func() { _ = lg.Close() })
	st, err := Open(filepath.Join(root, "store"), failingSealer{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	st.SetStatusLog(lg)

	if _, err := st.Create(Record{Kind: KindPlan, Project: "demo", Title: "doomed"}); err == nil {
		t.Fatal("Create succeeded; wanted the failing sealer to refuse the save")
	}
	if got := len(historyOf(t, lg, "doomed")); got != 0 {
		t.Fatalf("a failed save left %d history entries, want 0", got)
	}
}
