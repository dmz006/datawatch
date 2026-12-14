package autonomous

import (
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func openQueueManager(t *testing.T, dir string, audits *[]map[string]any) *Manager {
	t.Helper()
	m, err := NewManager(dir, Config{}, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	m.SetAuditFn(func(action string, details map[string]any) {
		if action == auditMergeQueueMove && audits != nil {
			*audits = append(*audits, details)
		}
	})
	return m
}

func openQueue(t *testing.T, m *Manager, project string) *MergeQueue {
	t.Helper()
	q, err := m.MergeQueue(project)
	if err != nil {
		t.Fatalf("MergeQueue(%q): %v", project, err)
	}
	return q
}

func queueEntry(automaton, tip string) MergeQueueEntry {
	return MergeQueueEntry{AutomatonID: automaton, Branch: "automaton/" + automaton, Tip: tip,
		Basis: MergeBasisReviewPassed, LandingKind: LandingKindDirect, TargetBranch: "trunk"}
}

// Source: landing queue design section 1, task 1: an entry moves to landed and survives a restart.
func TestQueueEntryMovesAndSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	var audits []map[string]any
	m := openQueueManager(t, dir, &audits)
	q := openQueue(t, m, "alpha")

	in := queueEntry("a1", "tip1")
	in.AutomationID, in.PlanRef, in.PlanPosition, in.GroupID = "chain1", "plan1", 2, "group1"
	e, added, err := q.Add(in)
	if err != nil || !added {
		t.Fatalf("Add: added=%v err=%v", added, err)
	}
	if e.ID == "" || e.Project != "alpha" || e.State != MergeQueueWaiting || e.Attempts != 1 ||
		e.EnteredAt.IsZero() || !e.StateAt.Equal(e.EnteredAt) {
		t.Fatalf("new entry = %+v", e)
	}
	moves := []MergeQueueMove{
		{State: MergeQueueRefreshing, RunID: "run1"},
		{State: MergeQueueChecking},
		{State: MergeQueueLanding},
		{State: MergeQueueLanded, MergeCommit: "commit1", Reason: "on the remote"},
	}
	for _, mv := range moves {
		if e, err = q.Move(e.ID, mv); err != nil {
			t.Fatalf("Move to %s: %v", mv.State, err)
		}
	}
	if e.State != MergeQueueLanded || e.RunID != "run1" || e.MergeCommit != "commit1" || e.Reason != "on the remote" {
		t.Fatalf("landed entry = %+v", e)
	}
	if len(audits) != len(moves)+1 {
		t.Fatalf("audit lines = %d, want one per move (%d)", len(audits), len(moves)+1)
	}
	if last := audits[len(audits)-1]; last["from"] != "landing" || last["to"] != "landed" ||
		last["entry_id"] != e.ID || last["automaton_id"] != "a1" || last["project"] != "alpha" {
		t.Fatalf("last audit line = %v", last)
	}

	restarted := openQueue(t, openQueueManager(t, dir, nil), "alpha")
	got, err := restarted.List()
	if err != nil {
		t.Fatalf("List after restart: %v", err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], e) {
		t.Fatalf("after restart = %+v, want the landed entry %+v", got, e)
	}
	if _, err := restarted.Move(e.ID, MergeQueueMove{State: MergeQueueWaiting}); err == nil {
		t.Fatal("a closed entry must not move again")
	}
	if _, err := restarted.Move("nosuch", MergeQueueMove{State: MergeQueueChecking}); err == nil {
		t.Fatal("moving an unknown entry must be an error")
	}

	if _, err := os.Stat(filepath.Join(dir, "autonomous", "merge-queue-alpha.json")); err != nil {
		t.Fatalf("the project's own queue file: %v", err)
	}
	other, err := openQueue(t, m, "beta").List()
	if err != nil || len(other) != 0 {
		t.Fatalf("another project's queue = %+v err=%v, want empty", other, err)
	}
	for _, bad := range []string{"", "a/b", `a\b`, "../alpha"} {
		if _, err := m.MergeQueue(bad); err == nil {
			t.Fatalf("project name %q must be refused", bad)
		}
	}
}

// Source: landing queue design section 1: a corrupt queue file is an error, never an empty queue.
func TestCorruptQueueFileIsAnErrorNeverEmpty(t *testing.T) {
	for name, body := range map[string]string{"damaged": "[{", "null": "null", "empty": ""} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			m := openQueueManager(t, dir, nil)
			open := openQueue(t, m, "alpha")
			path := filepath.Join(dir, "autonomous", "merge-queue-alpha.json")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := m.MergeQueue("alpha"); err == nil {
				t.Fatal("opening a corrupt queue must be an error")
			}
			if got, err := open.List(); err == nil {
				t.Fatalf("List on a corrupt file = %+v, want an error", got)
			}
			if _, _, err := open.Add(queueEntry("a1", "tip1")); err == nil {
				t.Fatal("Add on a corrupt file must be an error")
			}
			if _, err := open.Move("x", MergeQueueMove{State: MergeQueueChecking}); err == nil {
				t.Fatal("Move on a corrupt file must be an error")
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != body {
				t.Fatalf("the corrupt file was changed: %q err=%v", after, err)
			}
		})
	}
}

// Source: design read 2, section 1 change 6b: the key of an open entry is (Automaton, tip).
func TestSameAutomatonAndTipHasOneOpenEntry(t *testing.T) {
	dir := t.TempDir()
	var audits []map[string]any
	m := openQueueManager(t, dir, &audits)
	q := openQueue(t, m, "alpha")
	first, _, err := q.Add(queueEntry("a1", "tip1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.Move(first.ID, MergeQueueMove{State: MergeQueueChecking}); err != nil {
		t.Fatal(err)
	}
	lines := len(audits)
	for _, handle := range []*MergeQueue{q, openQueue(t, m, "alpha"), openQueue(t, openQueueManager(t, dir, nil), "alpha")} {
		again, added, err := handle.Add(queueEntry("a1", "tip1"))
		if err != nil || added || again.ID != first.ID || again.State != MergeQueueChecking {
			t.Fatalf("second Add = %+v added=%v err=%v, want the open entry %s", again, added, err, first.ID)
		}
	}
	if len(audits) != lines {
		t.Fatalf("a refused second entry wrote %d audit lines", len(audits)-lines)
	}
	moved, added, err := q.Add(queueEntry("a1", "tip2"))
	if err != nil || !added || moved.Attempts != 2 {
		t.Fatalf("a new tip: %+v added=%v err=%v, want a second entry, attempt 2", moved, added, err)
	}
	if _, err := q.Move(first.ID, MergeQueueMove{State: MergeQueueSentBack, Reason: "check failed"}); err != nil {
		t.Fatal(err)
	}
	back, added, err := q.Add(queueEntry("a1", "tip1"))
	if err != nil || !added || back.ID == first.ID || back.Attempts != 3 {
		t.Fatalf("after sent back: %+v added=%v err=%v, want a new entry, attempt 3", back, added, err)
	}
	all, err := q.List()
	if err != nil || len(all) != 3 {
		t.Fatalf("entries = %d err=%v, want 3: a closed entry is kept", len(all), err)
	}
	bad := queueEntry("a2", "tip1")
	bad.LandingKind = "direct_merge"
	if _, _, err := q.Add(bad); err == nil {
		t.Fatal("a landing kind outside the four names must be refused")
	}
	none := queueEntry("a2", "tip1")
	none.LandingKind = ""
	if _, added, err := q.Add(none); err != nil || !added {
		t.Fatalf("a project with no approved profile has an empty kind: added=%v err=%v", added, err)
	}
}

// Source: landing queue design section 1: every move writes the entry with its reason, and a queue that cannot be read is never empty.
func TestQueueRefusesWhatItCannotRecord(t *testing.T) {
	dir := t.TempDir()
	m := openQueueManager(t, dir, nil)
	q := openQueue(t, m, "alpha")
	for _, bad := range []MergeQueueEntry{queueEntry("", "tip1"), queueEntry("a1", "")} {
		if _, _, err := q.Add(bad); err == nil {
			t.Fatalf("an entry without an Automaton or a tip must be refused: %+v", bad)
		}
	}
	e, _, err := q.Add(queueEntry("a1", "tip1"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "autonomous", "merge-queue-alpha.json")
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("queue file: %v err=%v, want mode 0600", info, err)
	}
	if _, err := q.Move(e.ID, MergeQueueMove{State: "paused"}); err == nil {
		t.Fatal("a state the queue does not have must be refused")
	}
	time.Sleep(time.Millisecond)
	first, err := q.Move(e.ID, MergeQueueMove{State: MergeQueueLanding, Reason: "pushing", MergeCommit: "c1"})
	if err != nil || !first.StateAt.After(e.StateAt) {
		t.Fatalf("a move must carry its own time: %+v err=%v", first, err)
	}
	back, err := q.Move(e.ID, MergeQueueMove{State: MergeQueueWaiting})
	if err != nil || back.Reason != "" || back.MergeCommit != "c1" {
		t.Fatalf("the reason is replaced and the merge commit kept: %+v err=%v", back, err)
	}

	own := filepath.Dir(path)
	if err := os.Chmod(own, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(own, 0o700) })
	if _, added, err := q.Add(queueEntry("a2", "tip1")); err == nil || added {
		t.Fatalf("an entry that was not written must be an error: added=%v err=%v", added, err)
	}
	if _, err := q.Move(e.ID, MergeQueueMove{State: MergeQueueChecking}); err == nil {
		t.Fatal("a move that was not written must be an error")
	}
	if err := os.Chmod(own, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(filepath.Join(own, "merge-queue-beta.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.MergeQueue("beta"); err == nil {
		t.Fatal("a queue that cannot be read must be an error")
	}
}

// Source: landing queue design section 1: one queue per project, and no entry is lost between two handles.
func TestQueueHandlesDoNotLoseEachOthersEntries(t *testing.T) {
	m := openQueueManager(t, t.TempDir(), nil)
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		q := openQueue(t, m, "alpha")
		wg.Add(1)
		go func(tip string) {
			defer wg.Done()
			if _, _, err := q.Add(queueEntry("a-"+tip, tip)); err != nil {
				t.Error(err)
			}
		}(time.Duration(i).String())
	}
	wg.Wait()
	got, err := openQueue(t, m, "alpha").List()
	if err != nil || len(got) != 40 {
		t.Fatalf("entries = %d err=%v, want 40", len(got), err)
	}
}

// Source: landing queue design section 1: a move changes the entry it names and no other.
func TestQueueMoveChangesOnlyTheNamedEntry(t *testing.T) {
	m := openQueueManager(t, t.TempDir(), nil)
	q := openQueue(t, m, "alpha")
	first, _, err := q.Add(queueEntry("a1", "tip1"))
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := q.Add(queueEntry("a2", "tip2"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.Move("nosuch", MergeQueueMove{State: MergeQueueChecking}); err == nil {
		t.Fatal("moving an unknown entry must be an error")
	}
	moved, err := q.Move(second.ID, MergeQueueMove{State: MergeQueueChecking})
	if err != nil || moved.ID != second.ID {
		t.Fatalf("moved = %+v err=%v, want entry %s", moved, err, second.ID)
	}
	all, err := q.List()
	if err != nil || len(all) != 2 || all[0].ID != first.ID || all[0].State != MergeQueueWaiting ||
		all[1].State != MergeQueueChecking {
		t.Fatalf("entries = %+v err=%v, want only the second moved", all, err)
	}
}

// Source: landing queue design section 1: no move is lost between two handles.
func TestQueueHandlesDoNotLoseEachOthersMoves(t *testing.T) {
	m := openQueueManager(t, t.TempDir(), nil)
	var ids []string
	for i := 0; i < 40; i++ {
		tip := time.Duration(i).String()
		e, _, err := openQueue(t, m, "alpha").Add(queueEntry("a-"+tip, tip))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, e.ID)
	}
	var wg sync.WaitGroup
	for _, id := range ids {
		q := openQueue(t, m, "alpha")
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := q.Move(id, MergeQueueMove{State: MergeQueueChecking}); err != nil {
				t.Error(err)
			}
		}(id)
	}
	wg.Wait()
	got, err := openQueue(t, m, "alpha").List()
	if err != nil || len(got) != 40 {
		t.Fatalf("entries = %d err=%v, want 40", len(got), err)
	}
	for _, e := range got {
		if e.State != MergeQueueChecking {
			t.Fatalf("a move was lost: entry %s is %s", e.ID, e.State)
		}
	}
}
