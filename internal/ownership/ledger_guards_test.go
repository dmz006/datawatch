package ownership

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Source: docs/operations.md "Ownership ledger": a row ends by its end rule: owner_end, days_after_owner_end (days above zero), automation_completed_or_dropped or operator_releases.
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

// Source: docs/operations.md "Ownership ledger": a row file that cannot be read is skipped with a log line, and the others still load.
func TestUnreadableRowFileIsSkippedWithALogLine(t *testing.T) {
	dir := t.TempDir()
	owner := Ref{LevelTask, "t5"}
	l := openLedger(t, dir, nil, nil)
	register(t, l, worktreeRow("/work/good", owner))
	root := filepath.Join(dir, "ownership")
	if err := os.WriteFile(filepath.Join(root, "broken.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	got := openLedger(t, dir, nil, nil).Under(owner.Level, owner.ID)
	if len(got) != 1 || got[0].Name != "/work/good" {
		t.Fatalf("after reopen got %d rows, want only /work/good", len(got))
	}
	if !strings.Contains(logged.String(), "skipping") || !strings.Contains(logged.String(), "broken.json") {
		t.Fatalf("log = %q, want a skipping line naming broken.json", logged.String())
	}
}

// Source: docs/operations.md "Ownership ledger": a row file whose uid does not match its file name is skipped.
func TestRowFileWithMismatchedUIDIsSkipped(t *testing.T) {
	dir := t.TempDir()
	owner := Ref{LevelTask, "t6"}
	l := openLedger(t, dir, nil, nil)
	made := register(t, l, worktreeRow("/work/kept", owner))
	root := filepath.Join(dir, "ownership")
	raw, err := os.ReadFile(filepath.Join(root, made.UID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "other-name.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	got := openLedger(t, dir, nil, nil).Under(owner.Level, owner.ID)
	if len(got) != 1 || got[0].UID != made.UID {
		t.Fatalf("after reopen got %d rows, want only %s", len(got), made.UID)
	}
	if !strings.Contains(logged.String(), "uid does not match the file name") {
		t.Fatalf("log = %q, want the uid mismatch reason", logged.String())
	}
}

// Source: docs/operations.md "Ownership ledger": a row needs a name and an owner, or it is refused.
func TestRegisterRefusesRowWithoutNameOrOwner(t *testing.T) {
	l := openLedger(t, t.TempDir(), nil, nil)
	noName := worktreeRow("", Ref{LevelTask, "t7"})
	if _, err := l.Register(noName); err == nil {
		t.Fatal("row without a name: want an error")
	}
	noOwner := worktreeRow("/work/no-owner", Ref{})
	if _, err := l.Register(noOwner); err == nil {
		t.Fatal("row without an owner: want an error")
	}
	if got := l.Under(LevelTask, "t7"); len(got) != 0 {
		t.Fatalf("refused row was kept: %d rows", len(got))
	}
}

// Source: docs/operations.md "Ownership ledger": ids are made from the uid, and a taken prefix is passed over.
func TestNewIDFallsBackToTheWholeUIDWhenEveryPrefixIsTaken(t *testing.T) {
	l := openLedger(t, t.TempDir(), nil, nil)
	const uid = "0123456789abcdef0123"
	compact := uid
	for n := 12; n < len(compact); n += 2 {
		l.byID["own-"+compact[:n]] = "taken"
	}
	if got, want := l.newID(uid), "own-"+compact; got != want {
		t.Fatalf("newID = %q, want %q when every shorter id is taken", got, want)
	}
}

// Source: docs/operations.md "Ownership ledger": rows made in the same instant are listed by id, so the order is stable.
func TestUnderListsRowsMadeTogetherByID(t *testing.T) {
	l := openLedger(t, t.TempDir(), nil, nil)
	owner := Ref{LevelTask, "t8"}
	for _, name := range []string{"/work/c", "/work/a", "/work/b"} {
		register(t, l, worktreeRow(name, owner))
	}
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, uid := range l.byID {
		l.byUID[uid].CreatedAt = at
	}
	got := l.Under(owner.Level, owner.ID)
	if len(got) != 3 {
		t.Fatalf("rows = %d, want 3", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].ID >= got[i].ID {
			t.Fatalf("rows not listed by id: %q then %q", got[i-1].ID, got[i].ID)
		}
	}
}

// Source: docs/operations.md "Ownership ledger": days_after_owner_end needs the days set above zero, and any other end rule is refused.
func TestRegisterRefusesTheDaysRuleWithoutDaysAndUnknownRules(t *testing.T) {
	l := openLedger(t, t.TempDir(), nil, nil)
	owner := Ref{LevelTask, "t9"}
	for _, ew := range []EndsWhen{
		{Rule: EndsDaysAfterOwner},
		{Rule: EndsDaysAfterOwner, Days: -2},
		{Rule: EndRule("whenever")},
	} {
		in := worktreeRow("/work/bad-rule", owner)
		in.EndsWhen = ew
		if _, err := l.Register(in); err == nil {
			t.Fatalf("rule %+v was accepted, want an error", ew)
		}
	}
	if got := l.Under(owner.Level, owner.ID); len(got) != 0 {
		t.Fatalf("rows = %d, want none after refused rules", len(got))
	}
}
