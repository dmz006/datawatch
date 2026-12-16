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

// failRecordWrite puts a directory where the record is, so its write fails, and
// returns what puts the old record back.
func (f *historyFixture) failRecordWrite() (heal func()) {
	f.t.Helper()
	old := f.read(f.recordPath())
	if err := os.Remove(f.recordPath()); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Mkdir(f.recordPath(), 0o755); err != nil {
		f.t.Fatal(err)
	}
	return func() {
		f.t.Helper()
		if err := os.Remove(f.recordPath()); err != nil {
			f.t.Fatal(err)
		}
		f.write(f.recordPath(), old)
	}
}

func (f *historyFixture) write(path string, body []byte) {
	f.t.Helper()
	if err := os.WriteFile(path, body, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// crash saves and then puts the old record back, as a stop between the history
// append and the record write leaves it; the entries added since are lost.
func (f *historyFixture) crash(add int) {
	f.t.Helper()
	old, kept := f.read(f.recordPath()), len(f.all)
	f.add(f.prd(), add)
	f.save()
	f.write(f.recordPath(), old)
	f.all = f.all[:kept]
	f.reopen()
}

func (f *historyFixture) history() []string {
	f.t.Helper()
	return strings.Split(strings.TrimSuffix(string(f.read(f.historyPath())), "\n"), "\n")
}

func fullHistoryFixture(t *testing.T) *historyFixture {
	t.Helper()
	f := newHistoryFixture(t)
	f.add(f.prd(), maxDecisionsPerPRD)
	f.save()
	return f
}

// number makes the archive fixture's entries distinct. It writes without
// SavePRD, whose new update time would make the Automaton too young to archive.
func (f *historyFixture) number() {
	f.t.Helper()
	var err error
	f.s.WithLock(func() {
		for i := range f.s.prds[f.id].Decisions {
			f.s.prds[f.id].Decisions[i].Note = fmt.Sprintf("old %03d", i)
		}
		// Entries are never edited in a real record; forget the unedited ones.
		delete(f.s.rec.decWindow, f.id)
		err = f.s.persistPRD(f.id)
	})
	if err != nil {
		f.t.Fatal(err)
	}
	f.all = append(f.all, f.prd().Decisions...)
}

// archivedHistoryFixture is an archived Automaton with one later entry, so a
// restore leaves one entry over the cap.
func archivedHistoryFixture(t *testing.T) *historyFixture {
	t.Helper()
	s, dir := newArchiveStore(t)
	f := &historyFixture{t: t, dir: dir, s: s, id: fatArchiveFixture(t, s, PRDCompleted, 90*24*time.Hour)}
	f.number()
	if _, err := s.ArchiveAutomaton(f.id, archiveTestNow, archiveTestRetention); err != nil {
		t.Fatal(err)
	}
	p := f.prd()
	s.WithLock(func() { f.add(p, 1) })
	f.save()
	return f
}

// Source: docs/operations.md "Per-PRD records and side files" (decision history); operator decision 2026-12-13 "A, keep cap at 200".
func TestDecisionHistoryArchiveRewriteFailureLosesNothing(t *testing.T) {
	s, dir := newArchiveStore(t)
	f := &historyFixture{t: t, dir: dir, s: s, id: fatArchiveFixture(t, s, PRDCompleted, 90*24*time.Hour)}
	f.number()
	var heal func()
	s.archiveHook = func(stage string) error {
		if stage == archiveStageFileWritten {
			heal = f.failRecordWrite()
		}
		return nil
	}
	if _, err := s.ArchiveAutomaton(f.id, archiveTestNow, archiveTestRetention); err == nil {
		t.Fatal("archive succeeded although the record could not be written")
	}
	s.archiveHook = nil
	heal()
	p := f.prd()
	s.WithLock(func() { f.addTrimmed(p, 1) })
	f.save()
	f.check(1)
}

// Source: docs/operations.md "Per-PRD records and side files" (decision history); operator decision 2026-12-13 "A, keep cap at 200".
func TestDecisionHistoryRestoreFailureThenRetryWritesOnce(t *testing.T) {
	f := archivedHistoryFixture(t)
	heal := f.failRecordWrite()
	if err := f.s.RestoreFromArchive(f.id); err == nil {
		t.Fatal("restore succeeded although the record could not be written")
	}
	sameLines(t, "history after the failed restore", f.history(), historyLines(t, f.all[:1]))
	heal()
	if err := f.s.RestoreFromArchive(f.id); err != nil {
		t.Fatal(err)
	}
	f.check(1)
}

// Source: docs/operations.md "Per-PRD records and side files" (decision history); operator decision 2026-12-13 "A, keep cap at 200".
func TestDecisionHistoryFailedRecordWriteThenSaveAddsNoRepeat(t *testing.T) {
	failedCut := func(t *testing.T) (*historyFixture, []Decision, int) {
		t.Helper()
		f := fullHistoryFixture(t)
		held := append([]Decision(nil), f.prd().Decisions...)
		kept := len(f.all)
		heal := f.failRecordWrite()
		f.s.MutatePRD(f.id, func(p *PRD) bool { f.add(p, 5); return true })
		sameLines(t, "history after the failed write", f.history(), historyLines(t, f.all[:5]))
		heal()
		return f, held, kept
	}
	t.Run("memory kept, saved again", func(t *testing.T) {
		f, _, _ := failedCut(t)
		f.save()
		f.check(5)
		f.add(f.prd(), 3)
		f.save()
		f.check(8)
	})
	t.Run("memory kept, cuts more", func(t *testing.T) {
		f, _, _ := failedCut(t)
		f.s.MutatePRD(f.id, func(p *PRD) bool { f.add(p, 3); return true })
		f.check(8)
	})
	// A caller that puts its own memory back, as archive and restore do.
	for name, n := range map[string]int{"cuts fewer": 1, "cuts the same number": 5, "cuts more": 8} {
		t.Run("memory put back, "+name, func(t *testing.T) {
			f, held, kept := failedCut(t)
			p := f.prd()
			f.s.WithLock(func() { p.Decisions = held })
			f.all = f.all[:kept]
			f.add(f.prd(), n)
			f.save()
			sameLines(t, "history", f.history(), historyLines(t, f.all[:max(n, 5)]))
			f.add(f.prd(), 8)
			f.save()
			f.check(n + 8)
		})
	}
}

// Source: docs/operations.md "Per-PRD records and side files" (decision history); operator decision 2026-12-13 "A, keep cap at 200".
func TestDecisionHistoryReplayOfFewerEntriesAddsNoRepeat(t *testing.T) {
	for name, idle := range map[string]bool{"cuts at once": false, "a save that cuts nothing comes first": true} {
		t.Run(name, func(t *testing.T) {
			f := fullHistoryFixture(t)
			f.crash(5)
			if idle {
				f.save()
			}
			f.add(f.prd(), 1)
			f.save()
			sameLines(t, "history", f.history(), historyLines(t, f.all[:5]))
			f.add(f.prd(), 8)
			f.save()
			f.check(9)
		})
	}
	t.Run("an interrupted restore", func(t *testing.T) {
		f := archivedHistoryFixture(t)
		old := f.read(f.recordPath())
		archive := f.s.archiveFilePath(f.id)
		if err := f.s.RestoreFromArchive(f.id); err != nil {
			t.Fatal(err)
		}
		f.write(f.recordPath(), old)
		if err := os.Rename(archive+".restored", archive); err != nil {
			t.Fatal(err)
		}
		f.reopen()
		if err := f.s.RestoreFromArchive(f.id); err != nil {
			t.Fatal(err)
		}
		f.check(1)
	})
}

// Source: docs/operations.md "Per-PRD records and side files" (decision history); operator decision 2026-12-13 "A, keep cap at 200".
func TestDecisionHistoryHalfWrittenLineIsRepaired(t *testing.T) {
	for _, tc := range []struct {
		name        string
		whole, part int // whole lines of the interrupted block, then bytes of the next
		torn        int
	}{
		{"the first line of the block is torn", 0, 20, 1},
		{"whole lines and then a torn one", 2, 20, 1},
		{"a whole line lacks only its newline", 2, -1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fullHistoryFixture(t)
			f.add(f.prd(), 3)
			f.save()
			f.crash(5)
			lines := f.history()
			cut := strings.Join(lines[:3+tc.whole], "\n")
			if tc.part >= 0 {
				cut += "\n" + lines[3+tc.whole][:tc.part]
			}
			f.write(f.historyPath(), []byte(cut))
			f.add(f.prd(), 6)
			f.save()
			body := string(f.read(f.historyPath()))
			if !strings.HasPrefix(body, cut+"\n") || !strings.HasSuffix(body, "\n") {
				t.Fatal("earlier bytes changed, or a line is not ended")
			}
			var whole []string
			torn := 0
			for _, l := range f.history() {
				if json.Unmarshal([]byte(l), &Decision{}) != nil {
					torn++
					continue
				}
				whole = append(whole, l)
			}
			if torn != tc.torn {
				t.Fatalf("lines that do not parse = %d, want %d", torn, tc.torn)
			}
			sameLines(t, "history", whole, historyLines(t, f.all[:9]))
		})
	}
	t.Run("a second interrupted save after a torn line", func(t *testing.T) {
		f := fullHistoryFixture(t)
		f.crash(5)
		lines := f.history()
		f.write(f.historyPath(), []byte(lines[0]+"\n"+lines[1]+"\n"+lines[2][:20]))
		f.crash(5)
		f.add(f.prd(), 6)
		f.save()
		if got := len(f.history()); got != 7 { // six cut entries and the torn line
			t.Fatalf("history lines = %d, want 7: %v", got, f.history())
		}
	})
	t.Run("an append that fails part way, without a restart", func(t *testing.T) {
		f := fullHistoryFixture(t)
		if err := os.Mkdir(f.historyPath(), 0o755); err != nil {
			t.Fatal(err)
		}
		f.add(f.prd(), 5)
		if err := f.s.SavePRD(f.prd()); err == nil {
			t.Fatal("SavePRD succeeded although the history could not be written")
		}
		if err := os.Remove(f.historyPath()); err != nil {
			t.Fatal(err)
		}
		lines := historyLines(t, f.all[:3])
		f.write(f.historyPath(), []byte(lines[0]+"\n"+lines[1]+"\n"+lines[2][:20]))
		f.save()
		got := f.history()
		sameLines(t, "history", append(got[:2:2], got[3:]...), historyLines(t, f.all[:5]))
	})
}

// Source: docs/operations.md "Per-PRD records and side files" (decision history); operator decision 2026-12-13 "A, keep cap at 200".
func TestDecisionHistoryIdenticalEntriesAreBothKept(t *testing.T) {
	twins := func(t *testing.T) *historyFixture {
		t.Helper()
		f := newHistoryFixture(t)
		e := f.entry()
		f.all = append(f.all, e)
		f.prd().Decisions = []Decision{e, e}
		f.add(f.prd(), maxDecisionsPerPRD-2)
		f.save()
		return f
	}
	t.Run("two saves", func(t *testing.T) {
		f := twins(t)
		for n := 1; n <= 2; n++ {
			f.add(f.prd(), 1)
			f.save()
			f.check(n)
		}
	})
	t.Run("one save", func(t *testing.T) {
		f := twins(t)
		f.add(f.prd(), 2)
		f.save()
		f.check(2)
	})
	t.Run("two saves after a restart", func(t *testing.T) {
		f := twins(t)
		f.reopen()
		for n := 1; n <= 2; n++ {
			f.add(f.prd(), 1)
			f.save()
			f.check(n)
		}
	})
	t.Run("around a failed record write", func(t *testing.T) {
		f := newHistoryFixture(t)
		e, x := f.entry(), f.entry()
		f.all = append(f.all, e)
		f.prd().Decisions = []Decision{e, x, e}
		f.add(f.prd(), maxDecisionsPerPRD-3)
		f.save()
		heal := f.failRecordWrite()
		f.s.MutatePRD(f.id, func(p *PRD) bool { f.add(p, 1); return true })
		heal()
		for n := 2; n <= 3; n++ {
			f.add(f.prd(), 1)
			f.save()
			f.check(n)
		}
	})
}

// Source: docs/operations.md "Per-PRD records and side files" (decision history); operator decision 2026-12-13 "A, keep cap at 200".
func TestDecisionHistoryReplayBoundAfterARestart(t *testing.T) {
	// The record's oldest entry is a copy of the history's only line, or nearly one.
	for name, tc := range map[string]struct {
		change func(*Decision)
		lines  int
	}{
		"identical is taken as written": {func(*Decision) {}, 1},
		"another time":                  {func(d *Decision) { d.At = d.At.Add(time.Nanosecond) }, 2},
		"another kind":                  {func(d *Decision) { d.Kind += "x" }, 2},
		"another actor":                 {func(d *Decision) { d.Actor += "x" }, 2},
		"another note":                  {func(d *Decision) { d.Note += "x" }, 2},
	} {
		t.Run(name, func(t *testing.T) {
			f := newHistoryFixture(t)
			first := f.entry()
			second := first
			tc.change(&second)
			f.prd().Decisions = []Decision{first, second}
			f.add(f.prd(), maxDecisionsPerPRD-2)
			f.save()
			f.add(f.prd(), 1)
			f.save()
			f.reopen()
			f.add(f.prd(), 1)
			f.save()
			if got := len(f.history()); got != tc.lines {
				t.Fatalf("history lines = %d, want %d", got, tc.lines)
			}
		})
	}
	// The last 400 lines are read: an interrupted save of more repeats.
	for name, tc := range map[string]struct{ appended, lines int }{
		"400 lines are recognised": {2 * maxDecisionsPerPRD, 400},
		"401 lines are not":        {2*maxDecisionsPerPRD + 1, 402},
	} {
		t.Run(name, func(t *testing.T) {
			f := fullHistoryFixture(t)
			f.crash(tc.appended)
			f.add(f.prd(), 1)
			f.save()
			if got := len(f.history()); got != tc.lines {
				t.Fatalf("history lines = %d, want %d", got, tc.lines)
			}
		})
	}
}

// Source: docs/operations.md "Per-PRD records and side files" (decision history): "Each once also holds after a save that failed or was interrupted".
func TestDecisionHistoryRefusedLinkChangeWritesNothingTwice(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(dir, DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.store.CreatePRD("decision history", "/p", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	f := &historyFixture{t: t, dir: dir, s: m.store, id: p.ID}
	m.store.WithLock(func() { p.Project = "alpha" })
	f.add(p, maxDecisionsPerPRD)
	f.save()
	heal := f.failRecordWrite()
	if _, err := m.SetPRDProject(f.id, ""); err == nil {
		t.Fatal("link change succeeded although the record could not be written")
	}
	heal()
	f.add(f.prd(), 1)
	f.save()
	f.check(1)
}

// Source: docs/operations.md "Per-PRD records and side files" (decision history): "Each once also holds after a save that failed or was interrupted".
func TestDecisionHistoryFailedSaveKeepsTheWindowForIdenticalEntries(t *testing.T) {
	f := newHistoryFixture(t)
	e := f.entry()
	f.all = append(f.all, e)
	f.prd().Decisions = []Decision{e, e}
	f.add(f.prd(), maxDecisionsPerPRD-2)
	f.save()
	heal := f.failRecordWrite()
	f.addTrimmed(f.prd(), 1)
	if err := f.s.SavePRD(f.prd()); err == nil {
		t.Fatal("save succeeded although the record could not be written")
	}
	heal()
	f.addTrimmed(f.prd(), 1)
	f.save()
	f.check(2)
}
