package ownership

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Source: docs/operations.md, "Ownership ledger": one JSON file for each recorded thing; a row file that cannot be read is logged and skipped, and never fails the open.
func TestOpenIgnoresForeignFolderEntries(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	dir := t.TempDir()
	l := openLedger(t, dir, nil, nil)
	made := register(t, l, worktreeRow("/work/a", Ref{LevelTask, "t1"}))

	root := filepath.Join(dir, "ownership")
	if err := os.Mkdir(filepath.Join(root, "nested.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("not a row"), 0o600); err != nil {
		t.Fatal(err)
	}
	logged.Reset()

	l2 := openLedger(t, dir, nil, nil)
	if strings.Contains(logged.String(), "skipping") {
		t.Fatalf("open treated foreign entries as row files: %s", logged.String())
	}
	got := l2.Under(LevelTask, "t1")
	if len(got) != 1 || got[0].ID != made.ID {
		t.Fatalf("rows after reopen = %+v; the one real row must survive", got)
	}
}

// Source: docs/operations.md, "Ownership ledger": one JSON file for each recorded thing, and with encryption on only the kind, state, ids and dates stay readable — a row file without an id or uid is not a row.
func TestOpenRefusesRowsWithoutAnIDOrUID(t *testing.T) {
	dir := t.TempDir()
	openLedger(t, dir, nil, nil)
	root := filepath.Join(dir, "ownership")

	base := Row{
		Kind:     KindWorktree,
		Name:     "/work/a",
		Owner:    Ref{LevelTask, "t1"},
		EndsWhen: EndsWhen{Rule: EndsWithOwner},
		State:    StateAlive,
	}
	withoutID := base
	withoutID.ID = ""
	withoutID.UID = "bbbb0000-0000-0000-0000-00000000bbbb"
	withoutUID := base
	withoutUID.ID = "row-id-002" // uid stays zero; the file name is .json, so only the content can decide it

	for file, row := range map[string]Row{
		"bbbb0000-0000-0000-0000-00000000bbbb.json": withoutID,
		".json": withoutUID,
	} {
		raw, err := json.MarshalIndent(row, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, file), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	l := openLedger(t, dir, nil, nil)
	if got := l.Under(LevelTask, "t1"); len(got) != 0 {
		t.Fatalf("rows = %+v; the id-less and uid-less files are not rows", got)
	}
}

// Source: internal/ownership/ledger.go, the end-rule set: EndsWithAutomation is one of the rules a row may carry.
func TestRegisterAcceptsTheAutomationEndRule(t *testing.T) {
	l := openLedger(t, t.TempDir(), nil, nil)
	in := worktreeRow("/work/a", Ref{LevelTask, "t1"})
	in.EndsWhen = EndsWhen{Rule: EndsWithAutomation}
	made := register(t, l, in)
	if made.EndsWhen.Rule != EndsWithAutomation {
		t.Fatalf("rule = %s, want %s", made.EndsWhen.Rule, EndsWithAutomation)
	}
}
