package ownership

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func openLedger(t *testing.T, dir string, key []byte, audit AuditFunc) *Ledger {
	t.Helper()
	l, err := Open(dir, key, Options{Machine: "host-a", Audit: audit})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func worktreeRow(name string, owner Ref, parents ...Ref) Row {
	return Row{
		Kind: KindWorktree, Name: name, Repository: "/src/repo",
		Owner: owner, Parents: parents,
		EndsWhen:  EndsWhen{Rule: EndsWithOwner},
		CreatedBy: Creator{Place: "autonomous.EnsureWorktree", Actor: "system"},
	}
}

func register(t *testing.T, l *Ledger, in Row) Row {
	t.Helper()
	r, err := l.Register(in)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Source: ownership ledger design section 1, "one small file per row, atomic write, sealing inherited".
func TestRowSurvivesReopenAndIsSealed(t *testing.T) {
	dir := t.TempDir()
	key := []byte(strings.Repeat("k", 32))
	l := openLedger(t, dir, key, nil)
	in := worktreeRow("/work/secret-tree", Ref{LevelAutomaton, "automaton-77"}, Ref{LevelProject, "proj-x"})
	in.Evidence.Commit = "abc123"
	made := register(t, l, in)
	if made.ID == "" || made.UID == "" || made.State != StateAlive || made.Machine != "host-a" || made.CreatedAt.IsZero() {
		t.Fatalf("registered row is incomplete: %+v", made)
	}

	got := openLedger(t, dir, key, nil).Under(LevelAutomaton, "automaton-77")
	if len(got) != 1 || !reflect.DeepEqual(got[0], made) {
		t.Fatalf("after reopen got %+v, want %+v", got, made)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "ownership", made.UID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{"secret-tree", "automaton-77", "/src/repo", "abc123", "proj-x"} {
		if strings.Contains(string(raw), hidden) {
			t.Errorf("sealed file shows %q", hidden)
		}
	}
	second := register(t, l, worktreeRow("/work/secret-tree", Ref{LevelAutomaton, "automaton-77"}))
	if second.ID == made.ID || second.UID == made.UID {
		t.Fatalf("id reused: %s %s", second.ID, made.ID)
	}
}

// Source: ownership ledger design section 1, states: alive, ended, removed or work to keep, which returns to ended.
func TestRowStatesMoveOnlyForward(t *testing.T) {
	dir := t.TempDir()
	l := openLedger(t, dir, nil, nil)
	r := register(t, l, worktreeRow("/work/a", Ref{LevelAutomaton, "a1"}))

	refused := func(what string, _ Row, err error) {
		t.Helper()
		if !errors.Is(err, ErrMove) {
			t.Errorf("%s: err = %v, want ErrMove", what, err)
		}
	}
	moved := func(want State) func(Row, error) Row {
		return func(got Row, err error) Row {
			t.Helper()
			if err != nil || got.State != want {
				t.Fatalf("state = %q err = %v, want %q", got.State, err, want)
			}
			return got
		}
	}
	got, err := l.Remove(r.ID, Evidence{})
	refused("alive to removed", got, err)
	got, err = l.Keep(r.ID, "unlanded commits")
	refused("alive to work to keep", got, err)

	ended := moved(StateEnded)(l.End(r.ID))
	if ended.EndedAt == nil || ended.RemovedAt != nil {
		t.Fatalf("ended row times: %+v", ended)
	}
	kept := moved(StateKeep)(l.Keep(r.ID, "unlanded commits"))
	if kept.Evidence.Reason != "unlanded commits" {
		t.Fatalf("reason = %q", kept.Evidence.Reason)
	}
	got, err = l.Remove(r.ID, Evidence{})
	refused("work to keep to removed", got, err)
	got, err = l.NeverMade(r.ID)
	refused("work to keep to never made", got, err)

	again := moved(StateEnded)(l.End(r.ID))
	if !again.EndedAt.Equal(*ended.EndedAt) || again.Evidence.Reason != "" {
		t.Fatalf("return to ended: %+v", again)
	}
	gone := moved(StateRemoved)(l.Remove(r.UID, Evidence{RemovedCommit: "def456", Bytes: 12}))
	if gone.RemovedAt == nil || gone.Evidence.RemovedCommit != "def456" || gone.Evidence.Bytes != 12 {
		t.Fatalf("removed row: %+v", gone)
	}
	got, err = l.End(r.ID)
	refused("removed to ended", got, err)
	got, err = l.Keep(r.ID, "x")
	refused("removed to work to keep", got, err)

	failed := register(t, l, worktreeRow("/work/b", Ref{LevelAutomaton, "a1"}))
	never := moved(StateRemoved)(l.NeverMade(failed.ID))
	if never.Evidence.Reason != "never made" {
		t.Fatalf("reason = %q", never.Evidence.Reason)
	}
	if n := len(l.Named(KindWorktree, "/src/repo", "/work/b")); n != 0 {
		t.Fatalf("Named returns %d removed rows", n)
	}

	for _, row := range openLedger(t, dir, nil, nil).Under(LevelAutomaton, "a1") {
		if row.State != StateRemoved {
			t.Errorf("after reopen %s is %q", row.Name, row.State)
		}
	}
}

// Source: ownership ledger design section 1, "every write lands in the audit log".
func TestEveryWriteIsAudited(t *testing.T) {
	var events []string
	var last map[string]any
	l := openLedger(t, t.TempDir(), nil, func(action, subject string, details map[string]any) {
		events = append(events, action+" "+subject+" "+details["state"].(string))
		last = details
	})
	a := register(t, l, worktreeRow("/work/a", Ref{LevelTask, "t1"}))
	for _, step := range []func() (Row, error){
		func() (Row, error) { return l.End(a.ID) },
		func() (Row, error) { return l.End(a.ID) },
		func() (Row, error) { return l.Keep(a.ID, "dirty tree") },
		func() (Row, error) { return l.End(a.ID) },
		func() (Row, error) { return l.Remove(a.ID, Evidence{}) },
	} {
		if _, err := step(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := l.End(a.ID); err == nil {
		t.Fatal("a removed row ended again")
	}
	b := register(t, l, worktreeRow("/work/b", Ref{LevelTask, "t1"}))
	if _, err := l.NeverMade(b.ID); err != nil {
		t.Fatal(err)
	}
	want := []string{
		AuditCreated + " /work/a alive",
		AuditUpdated + " /work/a ended",
		AuditUpdated + " /work/a work_to_keep",
		AuditUpdated + " /work/a ended",
		AuditUpdated + " /work/a removed",
		AuditCreated + " /work/b alive",
		AuditUpdated + " /work/b removed",
	}
	if !slices.Equal(events, want) {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(events, "\n"), strings.Join(want, "\n"))
	}
	for k, v := range map[string]any{"id": b.ID, "uid": b.UID, "kind": "worktree", "actor": "system",
		"owner_level": "task", "owner_id": "t1", "from": "alive"} {
		if last[k] != v {
			t.Errorf("details[%q] = %v, want %v", k, last[k], v)
		}
	}
}

// Source: ownership ledger design section 1, "everything under this Automaton is one query".
func TestOwnerQueryFindsEverythingBelow(t *testing.T) {
	l := openLedger(t, t.TempDir(), nil, nil)
	chain := Ref{LevelAutomation, "chain"}
	one, two := Ref{LevelAutomaton, "one"}, Ref{LevelAutomaton, "two"}
	task := Ref{LevelTask, "task-1"}
	register(t, l, worktreeRow("/w/one", one, chain))
	register(t, l, worktreeRow("/w/one-task", task, chain, one))
	register(t, l, worktreeRow("/w/one-session", Ref{LevelSession, "s1"}, chain, one, task))
	register(t, l, worktreeRow("/w/two", two, chain))
	register(t, l, worktreeRow("/w/same-id-other-level", Ref{LevelSession, "one"}))

	names := func(rows []Row) []string {
		out := []string{}
		for _, r := range rows {
			out = append(out, r.Name)
		}
		slices.Sort(out)
		return out
	}
	for _, c := range []struct {
		at   Ref
		want []string
	}{
		{one, []string{"/w/one", "/w/one-session", "/w/one-task"}},
		{task, []string{"/w/one-session", "/w/one-task"}},
		{chain, []string{"/w/one", "/w/one-session", "/w/one-task", "/w/two"}},
		{Ref{LevelAutomaton, "none"}, []string{}},
	} {
		if got := names(l.Under(c.at.Level, c.at.ID)); !slices.Equal(got, c.want) {
			t.Errorf("Under(%s %s) = %v, want %v", c.at.Level, c.at.ID, got, c.want)
		}
	}
}

// Source: docs/operations.md "Ownership ledger", without a ledger nothing is recorded and creation goes on.
func TestNoLedgerSetMeansRegistrationDoesNothing(t *testing.T) {
	SetDefault(nil)
	r, err := Default().Register(worktreeRow("/w/x", Ref{LevelTask, "t"}))
	if err != nil || r.ID != "" {
		t.Fatalf("Register with no ledger = %+v, %v", r, err)
	}
	if _, err := Default().End(r.ID); err != nil {
		t.Fatal(err)
	}
	if got := Default().Under(LevelTask, "t"); len(got) != 0 {
		t.Fatalf("rows with no ledger: %v", got)
	}
	l := openLedger(t, t.TempDir(), nil, nil)
	SetDefault(l)
	defer SetDefault(nil)
	if Default() != l {
		t.Fatal("SetDefault did not set the ledger")
	}
}

// Source: docs/operations.md "Ownership ledger", each row names what it is, what owns it and when it ends.
func TestRegisterRefusesAnIncompleteRow(t *testing.T) {
	l := openLedger(t, t.TempDir(), nil, nil)
	owner := Ref{LevelTask, "t1"}
	for what, spoil := range map[string]func(*Row){
		"unknown kind":     func(r *Row) { r.Kind = "tarball" },
		"no name":          func(r *Row) { r.Name = "" },
		"no owner level":   func(r *Row) { r.Owner.Level = "" },
		"no owner id":      func(r *Row) { r.Owner.ID = "" },
		"no end rule":      func(r *Row) { r.EndsWhen = EndsWhen{} },
		"days without any": func(r *Row) { r.EndsWhen = EndsWhen{Rule: EndsDaysAfterOwner} },
	} {
		in := worktreeRow("/work/a", owner)
		spoil(&in)
		if _, err := l.Register(in); err == nil {
			t.Errorf("%s: registered", what)
		}
	}
	in := worktreeRow("/work/a", owner)
	in.EndsWhen = EndsWhen{Rule: EndsDaysAfterOwner, Days: 3}
	register(t, l, in)
	if got := l.Under(owner.Level, owner.ID); len(got) != 1 {
		t.Fatalf("rows = %d, want only the complete one", len(got))
	}
}

// Source: docs/howto/automaton-worktree-cleanup.md, "What the ownership pass finds": the pass reads every row of the ledger.
func TestAllListsEveryRowWhateverItsState(t *testing.T) {
	l, err := Open(t.TempDir(), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	owner := Ref{Level: LevelProduct, ID: "all-test"}
	one, _ := l.Register(Row{Kind: KindFolder, Name: "/a", Owner: owner, EndsWhen: EndsWhen{Rule: EndsWithOwner}})
	_, _ = l.Register(Row{Kind: KindFolder, Name: "/b", Owner: Ref{Level: LevelSession, ID: "s1"}, EndsWhen: EndsWhen{Rule: EndsWithOwner}})
	if _, err := l.NeverMade(one.ID); err != nil {
		t.Fatal(err)
	}
	if got := len(l.All()); got != 2 {
		t.Fatalf("All() has %d rows, want 2", got)
	}
	var none *Ledger
	if got := none.All(); got != nil {
		t.Fatalf("a nil ledger listed %d rows", len(got))
	}
}
