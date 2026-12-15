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

// Source: docs/operations.md "Ownership ledger": each row names when it ends, and the days rule needs a day count.
func TestRegisterAcceptsEachEndRule(t *testing.T) {
	l := openLedger(t, t.TempDir(), nil, nil)
	owner := Ref{LevelTask, "t2"}
	rules := []EndsWhen{
		{Rule: EndsWithOwner},
		{Rule: EndsWithAutomation},
		{Rule: EndsOnRelease},
		{Rule: EndsDaysAfterOwner, Days: 3},
	}
	for i, ew := range rules {
		in := worktreeRow("/work/rule-"+string(rune('a'+i)), owner)
		in.EndsWhen = ew
		register(t, l, in)
	}
	if got := l.Under(owner.Level, owner.ID); len(got) != len(rules) {
		t.Fatalf("rows = %d, want %d", len(got), len(rules))
	}
}

// Source: docs/operations.md "Ownership ledger": a row file without an id or a uid is not loaded.
func TestRowFileWithoutIDOrUIDIsNotLoaded(t *testing.T) {
	dir := t.TempDir()
	owner := Ref{LevelTask, "t3"}
	l := openLedger(t, dir, nil, nil)
	made := register(t, l, worktreeRow("/work/ok", owner))
	root := filepath.Join(dir, "ownership")
	raw, err := os.ReadFile(filepath.Join(root, made.UID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, edit func(map[string]any)) {
		t.Helper()
		m := map[string]any{}
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		edit(m)
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("noid-row.json", func(m map[string]any) { m["uid"] = "noid-row"; m["id"] = "" })
	write(".json", func(m map[string]any) { m["uid"] = "" })

	got := openLedger(t, dir, nil, nil).Under(owner.Level, owner.ID)
	if len(got) != 1 || got[0].UID != made.UID {
		t.Fatalf("after reopen got %d rows, want only %s", len(got), made.UID)
	}
}

// Source: docs/operations.md "Ownership ledger": the ledger reads only its row files and skips folders and other files without a log line.
func TestOnlyRowFilesAreReadFromTheFolder(t *testing.T) {
	dir := t.TempDir()
	l := openLedger(t, dir, nil, nil)
	register(t, l, worktreeRow("/work/real", Ref{LevelTask, "t4"}))
	root := filepath.Join(dir, "ownership")
	if err := os.Mkdir(filepath.Join(root, "stray.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	openLedger(t, dir, nil, nil)

	if strings.Contains(logged.String(), "skipping") {
		t.Fatalf("the ledger tried to read a non-row entry: %s", logged.String())
	}
}
