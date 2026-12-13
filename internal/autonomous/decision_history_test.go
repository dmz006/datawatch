package autonomous

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// historyFixture is one Automaton on a real store, plus every entry ever added
// to it: the history followed by the record must always be exactly that list.
type historyFixture struct {
	t    *testing.T
	dir  string
	s    *Store
	id   string
	next int
	all  []Decision
}

func newHistoryFixture(t *testing.T) *historyFixture {
	t.Helper()
	f := &historyFixture{t: t, dir: t.TempDir()}
	f.reopen()
	p, err := f.s.CreatePRD("decision history", "/p", "", "", "")
	if err != nil {
		t.Fatalf("CreatePRD: %v", err)
	}
	f.id = p.ID
	return f
}

func (f *historyFixture) reopen() {
	f.t.Helper()
	s, err := NewStore(f.dir)
	if err != nil {
		f.t.Fatalf("NewStore: %v", err)
	}
	f.s = s
}

func (f *historyFixture) prd() *PRD {
	f.t.Helper()
	p, ok := f.s.GetPRD(f.id)
	if !ok {
		f.t.Fatal("prd missing from the store")
	}
	return p
}

func (f *historyFixture) entry() Decision {
	d := Decision{
		At:   time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Add(time.Duration(f.next) * time.Second),
		Kind: "filler", Actor: "autonomous", Note: fmt.Sprintf("entry %03d", f.next),
	}
	f.next++
	f.all = append(f.all, d)
	return d
}

// add appends n entries with no trim, as most callers do.
func (f *historyFixture) add(p *PRD, n int) {
	for i := 0; i < n; i++ {
		p.Decisions = append(p.Decisions, f.entry())
	}
}

// addTrimmed appends n entries the way the add-and-trim call lines do.
func (f *historyFixture) addTrimmed(p *PRD, n int) {
	for i := 0; i < n; i++ {
		p.Decisions = trimDecisions(append(p.Decisions, f.entry()))
	}
}

func (f *historyFixture) save() {
	f.t.Helper()
	if err := f.s.SavePRD(f.prd()); err != nil {
		f.t.Fatalf("SavePRD: %v", err)
	}
}

func (f *historyFixture) recordPath() string {
	return filepath.Join(f.dir, "autonomous", "prds", f.id+".json")
}

func (f *historyFixture) historyPath() string {
	return filepath.Join(f.dir, "autonomous", "prds", f.id+".decisions.jsonl")
}

func (f *historyFixture) read(path string) []byte {
	f.t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	return b
}

func historyLines(t *testing.T, ds []Decision) []string {
	t.Helper()
	out := make([]string, 0, len(ds))
	for _, d := range ds {
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(b))
	}
	return out
}

func sameLines(t *testing.T, what string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d entries, want %d", what, len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s: entry %d is %.120s, want %.120s", what, i, got[i], want[i])
		}
	}
}

// check reads both files back: the history holds the oldest moved entries, one
// per line, and a reopened store holds all the others.
func (f *historyFixture) check(moved int) {
	f.t.Helper()
	body := string(f.read(f.historyPath()))
	if !strings.HasSuffix(body, "\n") {
		f.t.Fatal("history does not end in a newline")
	}
	sameLines(f.t, "history", strings.Split(strings.TrimSuffix(body, "\n"), "\n"), historyLines(f.t, f.all[:moved]))
	s, err := NewStore(f.dir)
	if err != nil {
		f.t.Fatal(err)
	}
	p, ok := s.GetPRD(f.id)
	if !ok {
		f.t.Fatal("prd missing after reopen")
	}
	sameLines(f.t, "record", historyLines(f.t, p.Decisions), historyLines(f.t, f.all[moved:]))
}

// Source: docs/operations.md "Per-PRD records and side files" (decision history); operator decision 2026-12-13 "A, keep cap at 200".
func TestDecisionHistoryKeepsTheEntriesTheCapDrops(t *testing.T) {
	f := newHistoryFixture(t)
	f.add(f.prd(), 250)
	f.save()
	f.check(50)
	f.save()
	f.check(50)
	f.add(f.prd(), 10)
	f.save()
	f.check(60)
	f.addTrimmed(f.prd(), 5)
	f.save()
	f.check(65)
	if !f.s.MutatePRD(f.id, func(p *PRD) bool { f.add(p, 3); return true }) {
		t.Fatal("MutatePRD did not apply")
	}
	f.check(68)
	// More than the cap at once, so the excess holds entries no window has seen.
	if err := f.s.CommitPRDIfRev(f.id, f.prd().Rev, func(p *PRD) bool { f.add(p, 205); return true }); err != nil {
		t.Fatalf("CommitPRDIfRev: %v", err)
	}
	f.check(273)
}

// Source: docs/operations.md "Per-PRD records and side files" (decision history); operator decision 2026-12-13 "A, keep cap at 200".
func TestDecisionHistoryBelowTheCapWritesNothing(t *testing.T) {
	f := newHistoryFixture(t)
	f.add(f.prd(), 199)
	f.save()
	if _, err := os.Stat(f.historyPath()); !os.IsNotExist(err) {
		t.Fatalf("history exists below the cap (err=%v)", err)
	}
	f.addTrimmed(f.prd(), 3)
	f.save()
	f.check(2)
}

// Source: docs/operations.md "Per-PRD records and side files" (decision history); operator decision 2026-12-13 "A, keep cap at 200".
func TestDecisionHistoryAfterARestartAddsNoRepeat(t *testing.T) {
	f := newHistoryFixture(t)
	f.add(f.prd(), 250)
	// The last entry of the replayed batch below is longer than one tail read.
	p := f.prd()
	p.Decisions[73].Note += strings.Repeat(" long", 4000)
	f.all[73] = p.Decisions[73]
	f.save()
	f.add(f.prd(), 10)
	f.save()
	f.check(60)

	f.reopen()
	f.addTrimmed(f.prd(), 4)
	f.save()
	f.check(64)

	// A crash after the history append and before the record write leaves the
	// old record beside the new history.
	old := f.read(f.recordPath())
	kept := len(f.all)
	f.add(f.prd(), 10)
	f.save()
	f.check(74)
	if err := os.WriteFile(f.recordPath(), old, 0o644); err != nil {
		t.Fatal(err)
	}
	f.all = f.all[:kept]
	f.reopen()
	f.add(f.prd(), 10)
	f.save()
	f.check(74)
}

// Source: docs/operations.md "Per-PRD records and side files" (decision history); operator decision 2026-12-13 "A, keep cap at 200".
func TestDecisionHistoryWriteFailureKeepsTheEntries(t *testing.T) {
	block := func(f *historyFixture) {
		f.t.Helper()
		if err := os.Mkdir(f.historyPath(), 0o755); err != nil {
			f.t.Fatal(err)
		}
	}
	refused := func(f *historyFixture, held int) {
		f.t.Helper()
		before := f.read(f.recordPath())
		err := f.s.SavePRD(f.prd())
		if err == nil || !strings.Contains(err.Error(), f.id) {
			f.t.Fatalf("SavePRD error = %v, want one naming %s", err, f.id)
		}
		if got := len(f.prd().Decisions); got != held {
			f.t.Fatalf("memory holds %d entries, want %d", got, held)
		}
		if string(f.read(f.recordPath())) != string(before) {
			f.t.Fatal("record changed although the history was not written")
		}
		if left, err := os.ReadDir(f.historyPath()); err != nil || len(left) != 0 {
			f.t.Fatalf("history path: %d files, err=%v", len(left), err)
		}
		if err := os.Remove(f.historyPath()); err != nil {
			f.t.Fatal(err)
		}
	}

	t.Run("untrimmed save", func(t *testing.T) {
		f := newHistoryFixture(t)
		block(f)
		f.add(f.prd(), 250)
		refused(f, 250)
		f.save()
		f.check(50)
		f.save()
		f.check(50)
	})
	t.Run("entry already cut in memory", func(t *testing.T) {
		f := newHistoryFixture(t)
		f.add(f.prd(), 200)
		f.save()
		block(f)
		f.addTrimmed(f.prd(), 1)
		refused(f, 200)
		f.save()
		f.check(1)
	})
}

// Source: docs/operations.md "Per-PRD records and side files" (decision history); operator decision 2026-12-13 "A, keep cap at 200".
func TestDecisionHistoryGoesWithTheAutomaton(t *testing.T) {
	gone := func(t *testing.T, paths ...string) {
		t.Helper()
		for _, path := range paths {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Errorf("%s still there (err=%v)", path, err)
			}
		}
	}
	t.Run("with a child", func(t *testing.T) {
		f := newHistoryFixture(t)
		f.add(f.prd(), 250)
		f.save()
		child, err := f.s.CreatePRDWithParent("child", "/p", "", "", "", f.id, "", 1)
		if err != nil {
			t.Fatal(err)
		}
		c := &historyFixture{t: t, dir: f.dir, s: f.s, id: child.ID}
		c.add(child, 250)
		c.save()
		c.check(50)
		f.check(50)
		if err := f.s.DeletePRD(f.id); err != nil {
			t.Fatalf("DeletePRD: %v", err)
		}
		gone(t, f.recordPath(), f.historyPath(), c.recordPath(), c.historyPath())
	})
	t.Run("history that cannot be removed keeps the record", func(t *testing.T) {
		f := newHistoryFixture(t)
		if err := os.MkdirAll(filepath.Join(f.historyPath(), "x"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := f.s.DeletePRD(f.id); err == nil {
			t.Fatal("DeletePRD succeeded although the history stayed")
		}
		f.read(f.recordPath())
	})
}
