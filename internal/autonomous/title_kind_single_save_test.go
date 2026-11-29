package autonomous

// A title and who wrote it are saved in one write. A forced stop between the
// title's save and a later save must never leave a new title on disk unmarked,
// because re-planning would then replace a title a person typed. Each test
// copies the data folder at a save point (the kill point) and reloads it.

import (
	"os"
	"path/filepath"
	"testing"
)

// copyDataFolderForKillTest copies every regular file under from into to.
func copyDataFolderForKillTest(t *testing.T, from, to string) {
	t.Helper()
	if err := filepath.Walk(from, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		if info.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o700)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), b, 0o600)
	}); err != nil {
		t.Fatal(err)
	}
}

// TestOperatorTitleEditKilledAtDecisionSaveKeepsTypedKind: the operator's edit
// is killed at the save that records the edit. The typed title on disk must
// carry the typed kind, so a later plan cannot replace it.
func TestOperatorTitleEditKilledAtDecisionSaveKeepsTypedKind(t *testing.T) {
	for _, start := range []string{"", TitleKindPlanned} {
		dir := t.TempDir()
		m, err := NewManager(dir, DefaultConfig(), nil)
		if err != nil {
			t.Fatal(err)
		}
		prd, err := m.CreatePRD("spec", t.TempDir(), "", "", EffortNormal)
		if err != nil {
			t.Fatal(err)
		}
		if start != "" {
			m.Store().MutatePRD(prd.ID, func(p *PRD) bool {
				p.Title, p.TitleKind = "Earlier plan name", start
				return true
			})
		}
		atKill := t.TempDir()
		saves := 0
		m.Store().SavePRDFailHook = func(*PRD) bool {
			saves++
			copyDataFolderForKillTest(t, dir, atKill)
			return false
		}
		if _, err := m.EditPRDFields(prd.ID, "Operator typed name", "", "operator"); err != nil {
			t.Fatal(err)
		}
		m.Store().SavePRDFailHook = nil
		if saves == 0 {
			t.Fatalf("start kind %q: no decision save reached the kill point", start)
		}

		m2, err := NewManager(atKill, DefaultConfig(), nil)
		if err != nil {
			t.Fatal(err)
		}
		p, ok := m2.Store().GetPRD(prd.ID)
		if !ok {
			t.Fatal("record missing after kill")
		}
		if p.Title != "Operator typed name" || p.TitleKind != TitleKindTyped {
			t.Fatalf("start kind %q: on disk at the kill title=%q kind=%q, want the typed title with kind %q",
				start, p.Title, p.TitleKind, TitleKindTyped)
		}
		m2.Store().WithLock(func() { applyPlannedTitle(p, "Ship it") })
		if p.Title != "Operator typed name" {
			t.Errorf("start kind %q: typed title replaced by re-planning: %q", start, p.Title)
		}
	}
}

// TestDatawatchTitleWriteSavesTitleAndKindTogether: a datawatch title write
// over a typed title must not leave the new title marked typed on disk at any
// save point, and must clear the typed mark in the record it saves.
func TestDatawatchTitleWriteSavesTitleAndKindTogether(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(dir, DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	prd, err := m.CreatePRD("spec", t.TempDir(), "", "", EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.EditPRDFields(prd.ID, "Operator typed name", "", "operator"); err != nil {
		t.Fatal(err)
	}

	atKill := t.TempDir()
	const datawatchTitle = "Defect batch title"
	m.Store().SavePRDFailHook = func(*PRD) bool {
		copyDataFolderForKillTest(t, dir, atKill)
		m2, err := NewManager(atKill, DefaultConfig(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if p, ok := m2.Store().GetPRD(prd.ID); ok && p.Title == datawatchTitle && p.TitleKind == TitleKindTyped {
			t.Errorf("save point holds datawatch title %q marked typed; title and kind must be saved together", datawatchTitle)
		}
		return false
	}
	if _, err := m.Store().UpdatePRDFieldsDatawatch(prd.ID, datawatchTitle, ""); err != nil {
		t.Fatalf("UpdatePRDFieldsDatawatch: %v", err)
	}
	m.Store().SavePRDFailHook = nil

	m2, err := NewManager(dir, DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := m2.Store().GetPRD(prd.ID)
	if !ok {
		t.Fatal("record missing after datawatch write")
	}
	if p.Title != datawatchTitle || p.TitleKind == TitleKindTyped {
		t.Fatalf("after datawatch write title=%q kind=%q, want %q not typed", p.Title, p.TitleKind, datawatchTitle)
	}
}
