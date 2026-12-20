package autonomous

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/ownership"
)

type fakeFindings struct {
	mu       sync.Mutex
	open     map[string]OwnershipFinding
	created  []string
	closed   []string
	openErr  error
	raiseErr error
	notify   chan struct{}
	closeErr error
}

func newFakeFindings() *fakeFindings { return &fakeFindings{open: map[string]OwnershipFinding{}} }

func (f *fakeFindings) Open() ([]OwnershipFinding, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []OwnershipFinding
	for _, v := range f.open {
		out = append(out, v)
	}
	return out, f.openErr
}

func (f *fakeFindings) Raise(x OwnershipFinding) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.raiseErr != nil {
		return f.raiseErr
	}
	if _, ok := f.open[x.Title]; !ok {
		f.open[x.Title] = x
		f.created = append(f.created, x.Title)
		if f.notify != nil {
			select {
			case f.notify <- struct{}{}:
			default:
			}
		}
	}
	return nil
}

func (f *fakeFindings) Close(x OwnershipFinding) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closeErr != nil {
		return f.closeErr
	}
	delete(f.open, x.Title)
	f.closed = append(f.closed, x.Title)
	return nil
}

func reconcileTestLedger(t *testing.T) *ownership.Ledger {
	t.Helper()
	l, err := ownership.Open(t.TempDir(), nil, ownership.Options{Machine: "test"})
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	return l
}

var reconcileOwner = ownership.Ref{Level: ownership.LevelProduct, ID: "reconcile-test"}

func registerThing(t *testing.T, l *ownership.Ledger, kind ownership.Kind, repo, name string, ends ownership.EndsWhen) ownership.Row {
	t.Helper()
	if ends.Rule == "" {
		ends.Rule = ownership.EndsWithOwner
	}
	r, err := l.Register(ownership.Row{Kind: kind, Name: name, Repository: repo, Owner: reconcileOwner, EndsWhen: ends})
	if err != nil {
		t.Fatalf("register %s %s: %v", kind, name, err)
	}
	return r
}

func ledgerRows(l *ownership.Ledger) func() []ownership.Row {
	return func() []ownership.Row { return l.Under(reconcileOwner.Level, reconcileOwner.ID) }
}

func rowState(t *testing.T, l *ownership.Ledger, id string) ownership.Row {
	t.Helper()
	for _, r := range l.Under(reconcileOwner.Level, reconcileOwner.ID) {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("row %s not found", id)
	return ownership.Row{}
}

func reconcileGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func reconcileRepo(t *testing.T, branches ...string) string {
	t.Helper()
	dir := t.TempDir()
	reconcileGit(t, dir, "init", "-q", "-b", "main")
	reconcileGit(t, dir, "commit", "-q", "--allow-empty", "-m", "first")
	for _, b := range branches {
		reconcileGit(t, dir, "branch", b)
	}
	return dir
}

func reconcileMkdir(t *testing.T, parent, name string) string {
	t.Helper()
	p := filepath.Join(parent, name)
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func startChildIn(t *testing.T, dir string) (pid int, started string, stop func()) {
	t.Helper()
	cmd := exec.Command("sleep", "60")
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}
	var once sync.Once
	stop = func() {
		once.Do(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
	}
	t.Cleanup(stop)
	_, started, ok := ProcessStat(cmd.Process.Pid)
	if !ok {
		t.Fatal("the child has no process record")
	}
	return cmd.Process.Pid, started, stop
}

func reconcilePlacesFor(repo, work, temp string) reconcilePlaces {
	return reconcilePlaces{
		Repos: []string{repo}, WorkRoot: work, TempRoot: temp,
		DaemonStart: time.Now().Add(-time.Hour), Now: time.Now(), CleanupMode: config.CleanupModeReport, SlowDue: true,
	}
}

func wantedTitles(res reconcileResult) []string {
	var out []string
	for _, f := range res.Wanted {
		out = append(out, f.Title)
	}
	slices.Sort(out)
	return out
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestUnownedBranchFolderAndProcessAreFound(t *testing.T) {
	l := reconcileTestLedger(t)
	repo := reconcileRepo(t, "automaton/orphan", "feature/not-datawatch")
	temp := t.TempDir()
	orphan := reconcileMkdir(t, temp, "datawatch-orphan")
	foreign := reconcileMkdir(t, temp, "someone-elses")
	pid, started, stop := startChildIn(t, filepath.Join(orphan))
	_, _, _ = startChildIn(t, foreign)
	in := reconcileInput{Ledger: l, Rows: ledgerRows(l), Places: reconcilePlacesFor(repo, t.TempDir(), temp)}

	res := reconcileOwnership(context.Background(), in)
	procName := strconv.Itoa(pid) + " " + started
	want := []string{
		"no owner: branch automaton/orphan",
		"no owner: folder " + orphan,
		"no owner: process " + procName,
	}
	slices.Sort(want)
	if got := wantedTitles(res); !slices.Equal(got, want) {
		t.Fatalf("findings = %q, want %q", got, want)
	}

	w := newFakeFindings()
	for pass := 1; pass <= 2; pass++ {
		if err := publishFindings(w, reconcileOwnership(context.Background(), in).Wanted); err != nil {
			t.Fatalf("pass %d: %v", pass, err)
		}
		if len(w.created) != 3 {
			t.Fatalf("after pass %d the writer made %d findings: %q", pass, len(w.created), w.created)
		}
	}

	registerThing(t, l, ownership.KindBranch, rowPath(repo), "automaton/orphan", ownership.EndsWhen{})
	registerThing(t, l, ownership.KindFolder, "", orphan, ownership.EndsWhen{})
	registerThing(t, l, ownership.KindProcess, "", procName, ownership.EndsWhen{})
	if err := publishFindings(w, reconcileOwnership(context.Background(), in).Wanted); err != nil {
		t.Fatal(err)
	}
	if len(w.open) != 0 || len(w.closed) != 3 {
		t.Fatalf("after the rows were written: open %d, closed %q", len(w.open), w.closed)
	}
	if _, err := os.Stat(orphan); err != nil {
		t.Errorf("the folder was removed: %v", err)
	}
	if _, _, ok := ProcessStat(pid); !ok {
		t.Error("the process was stopped")
	}
	if out, err := runGitInCtx(context.Background(), repo, "rev-parse", "--verify", "refs/heads/automaton/orphan"); err != nil {
		t.Errorf("the branch was removed: %v %s", err, out)
	}
	stop()
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestReconcileClosesRowsWhoseThingIsGone(t *testing.T) {
	l := reconcileTestLedger(t)
	repo := reconcileRepo(t, "automaton/kept")
	remote := t.TempDir()
	reconcileGit(t, remote, "init", "-q", "--bare", "-b", "main")
	reconcileGit(t, repo, "remote", "add", "origin", remote)
	reconcileGit(t, repo, "push", "-q", "origin", "main", "automaton/kept")
	temp := t.TempDir()
	pid, started, stop := startChildIn(t, temp)
	stop()

	missing := filepath.Join(temp, "datawatch-missing")
	repoKey := rowPath(repo)
	rows := map[string]ownership.Row{
		"folder":      registerThing(t, l, ownership.KindFolder, "", missing, ownership.EndsWhen{}),
		"branch":      registerThing(t, l, ownership.KindBranch, repoKey, "automaton/vanished", ownership.EndsWhen{}),
		"pushed":      registerThing(t, l, ownership.KindPushedBranch, repoKey, "origin/automaton/vanished", ownership.EndsWhen{}),
		"process":     registerThing(t, l, ownership.KindProcess, "", strconv.Itoa(pid)+" "+started, ownership.EndsWhen{}),
		"keptBranch":  registerThing(t, l, ownership.KindBranch, repoKey, "automaton/kept", ownership.EndsWhen{}),
		"keptPushed":  registerThing(t, l, ownership.KindPushedBranch, repoKey, "origin/automaton/kept", ownership.EndsWhen{}),
		"keptFolder":  registerThing(t, l, ownership.KindFolder, "", reconcileMkdir(t, temp, "datawatch-here"), ownership.EndsWhen{}),
		"checkpoint":  registerThing(t, l, ownership.KindCheckpoint, repoKey, "checkpoint-1", ownership.EndsWhen{}),
		"unreadable":  registerThing(t, l, ownership.KindProcess, "", "not-a-pid", ownership.EndsWhen{}),
		"keptRemote":  registerThing(t, l, ownership.KindPushedBranch, repoKey, "nowhere/automaton/x", ownership.EndsWhen{}),
		"noStart":     registerThing(t, l, ownership.KindProcess, "", strconv.Itoa(pid)+" ", ownership.EndsWhen{}),
		"keptProcess": registerThing(t, l, ownership.KindProcess, "", strconv.Itoa(os.Getpid())+" 0", ownership.EndsWhen{}),
	}
	places := reconcilePlacesFor(repo, t.TempDir(), temp)

	places.SlowDue = false
	first := reconcileOwnership(context.Background(), reconcileInput{Ledger: l, Rows: ledgerRows(l), Places: places})
	if len(first.Settled) != 5 || first.Remote {
		t.Fatalf("without the remote: settled %d rows, remote read %v", len(first.Settled), first.Remote)
	}
	if got := rowState(t, l, rows["pushed"].ID); got.State != ownership.StateAlive {
		t.Fatalf("the remote was read out of turn: pushed row is %s", got.State)
	}

	places.SlowDue = true
	res := reconcileOwnership(context.Background(), reconcileInput{Ledger: l, Rows: ledgerRows(l), Places: places})
	for _, name := range []string{"folder", "branch", "pushed", "process", "noStart"} {
		got := rowState(t, l, rows[name].ID)
		if got.State != ownership.StateRemoved || got.Evidence.Reason != "gone" {
			t.Errorf("%s row: %s, reason %q; want removed, gone", name, got.State, got.Evidence.Reason)
		}
	}
	for _, name := range []string{"keptBranch", "keptPushed", "keptRemote", "keptFolder", "checkpoint", "unreadable"} {
		if got := rowState(t, l, rows[name].ID); got.State != ownership.StateAlive {
			t.Errorf("%s row: %s, want alive", name, got.State)
		}
	}
	if got := rowState(t, l, rows["keptProcess"].ID); got.State != ownership.StateRemoved {
		t.Errorf("a pid reused by another start time: %s, want removed", got.State)
	}
	if len(res.Settled) != 1 || !res.Remote {
		t.Errorf("settled %d rows, remote read %v", len(res.Settled), res.Remote)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestReconcileRaisesEndedRowsPastTheirEnd(t *testing.T) {
	l := reconcileTestLedger(t)
	repo := reconcileRepo(t, "automaton/ended-branch")
	repoKey := rowPath(repo)
	temp := t.TempDir()
	endedFolder := reconcileMkdir(t, temp, "datawatch-ended")
	heldFolder := reconcileMkdir(t, temp, "datawatch-days")
	released := reconcileMkdir(t, temp, "datawatch-released")
	cache := reconcileMkdir(t, temp, "datawatch-cache")
	tree := reconcileMkdir(t, temp, "datawatch-tree")
	alive := reconcileMkdir(t, temp, "datawatch-alive")
	ended := func(kind ownership.Kind, repository, name string, ends ownership.EndsWhen) {
		r := registerThing(t, l, kind, repository, name, ends)
		if _, err := l.End(r.ID); err != nil {
			t.Fatal(err)
		}
	}
	ended(ownership.KindFolder, "", endedFolder, ownership.EndsWhen{})
	ended(ownership.KindFolder, "", heldFolder, ownership.EndsWhen{Rule: ownership.EndsDaysAfterOwner, Days: 7})
	ended(ownership.KindFolder, "", released, ownership.EndsWhen{Rule: ownership.EndsOnRelease})
	ended(ownership.KindCache, "", cache, ownership.EndsWhen{})
	ended(ownership.KindBranch, repoKey, "automaton/ended-branch", ownership.EndsWhen{})
	ended(ownership.KindWorktree, repoKey, tree, ownership.EndsWhen{})
	vanished := filepath.Join(temp, "datawatch-vanished")
	ended(ownership.KindFolder, "", vanished, ownership.EndsWhen{})
	registerThing(t, l, ownership.KindFolder, "", alive, ownership.EndsWhen{})
	in := reconcileInput{Ledger: l, Rows: ledgerRows(l), Places: reconcilePlacesFor(repo, t.TempDir(), t.TempDir())}

	in.Places.CleanupMode = config.CleanupModeOn
	got := wantedTitles(reconcileOwnership(context.Background(), in))
	want := []string{
		"1 cache ended, not removed (removal is off): list them with the ledger command",
		"owner ended, not removed: branch automaton/ended-branch",
		"owner ended, not removed: folder " + endedFolder,
		"owner ended, not removed: worktree " + tree,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("cleanup on: %q, want %q", got, want)
	}
	if rows := l.Named(ownership.KindFolder, "", vanished); len(rows) != 0 {
		t.Errorf("the ended row of a folder that is gone is still %s", rows[0].State)
	}

	in.Places.CleanupMode = config.CleanupModeReport
	got = wantedTitles(reconcileOwnership(context.Background(), in))
	want = []string{
		"1 branch ended, not removed (removal is off): list them with the ledger command",
		"1 cache ended, not removed (removal is off): list them with the ledger command",
		"1 folder ended, not removed (removal is off): list them with the ledger command",
		"1 worktree ended, not removed (removal is off): list them with the ledger command",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("cleanup report: %q, want %q", got, want)
	}

	in.Places.Now = time.Now().AddDate(0, 0, 8)
	in.Places.CleanupMode = config.CleanupModeOn
	got = wantedTitles(reconcileOwnership(context.Background(), in))
	if !slices.Contains(got, "owner ended, not removed: folder "+heldFolder) || slices.Contains(got, "owner ended, not removed: folder "+released) {
		t.Fatalf("eight days on: %q", got)
	}
	for _, p := range []string{endedFolder, heldFolder, released, cache, tree, alive} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was removed: %v", p, err)
		}
	}
	if out, err := runGitInCtx(context.Background(), repo, "rev-parse", "--verify", "refs/heads/automaton/ended-branch"); err != nil {
		t.Errorf("the branch was removed: %v %s", err, out)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestReconcileCountsThingsMadeBeforeTheLedger(t *testing.T) {
	l := reconcileTestLedger(t)
	repo := reconcileRepo(t, "automaton/one", "automaton/two")
	temp := t.TempDir()
	reconcileMkdir(t, temp, "datawatch-a")
	reconcileMkdir(t, temp, "datawatch-b")
	reconcileMkdir(t, temp, "datawatch-c")
	in := reconcileInput{Ledger: l, Places: reconcilePlacesFor(repo, t.TempDir(), temp)}
	in.Places.DaemonStart = time.Now().Add(time.Hour)

	res := reconcileOwnership(context.Background(), in)
	want := []string{"2 branch made before the ledger have no row", "3 folder made before the ledger have no row"}
	if got := wantedTitles(res); !slices.Equal(got, want) {
		t.Fatalf("findings = %q, want %q", got, want)
	}
	if len(res.Old[ownership.KindBranch]) != 2 || len(res.Old[ownership.KindFolder]) != 3 {
		t.Errorf("the log lists %d branches and %d folders", len(res.Old[ownership.KindBranch]), len(res.Old[ownership.KindFolder]))
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestReconcileEndsAnAliveFolderRowOfAnEarlierRunUnlessHeld(t *testing.T) {
	l := reconcileTestLedger(t)
	repo := reconcileRepo(t)
	temp := t.TempDir()
	free := reconcileMkdir(t, temp, "datawatch-free")
	busy := reconcileMkdir(t, temp, "datawatch-busy")
	freeRow := registerThing(t, l, ownership.KindFolder, "", free, ownership.EndsWhen{})
	busyRow := registerThing(t, l, ownership.KindFolder, "", busy, ownership.EndsWhen{})
	alreadyEnded := registerThing(t, l, ownership.KindFolder, "", reconcileMkdir(t, temp, "datawatch-ended"), ownership.EndsWhen{})
	if _, err := l.End(alreadyEnded.ID); err != nil {
		t.Fatal(err)
	}
	cacheRow := registerThing(t, l, ownership.KindCache, "", reconcileMkdir(t, temp, "datawatch-cache"), ownership.EndsWhen{})
	startChildIn(t, busy)
	in := reconcileInput{Ledger: l, Rows: ledgerRows(l), Places: reconcilePlacesFor(repo, t.TempDir(), temp)}

	reconcileOwnership(context.Background(), in)
	for _, r := range []ownership.Row{freeRow, busyRow, cacheRow} {
		if got := rowState(t, l, r.ID); got.State != ownership.StateAlive {
			t.Fatalf("a row of this run changed: %s is %s", r.Name, got.State)
		}
	}

	in.Places.DaemonStart = time.Now().Add(time.Hour)
	res := reconcileOwnership(context.Background(), in)
	if got := rowState(t, l, freeRow.ID); got.State != ownership.StateEnded {
		t.Errorf("the free folder row is %s, want ended", got.State)
	}
	if got := rowState(t, l, busyRow.ID); got.State != ownership.StateAlive {
		t.Errorf("a folder with a process in it: %s, want alive", got.State)
	}
	if got := rowState(t, l, cacheRow.ID); got.State != ownership.StateAlive {
		t.Errorf("a cache row: %s, want alive", got.State)
	}
	if len(res.Ended) != 1 {
		t.Errorf("ended %d rows", len(res.Ended))
	}
	if _, err := os.Stat(free); err != nil {
		t.Errorf("the folder was removed: %v", err)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestReconcileFindsUnownedWorkTreeAndRebaseHolderOnlyInOwnPlaces(t *testing.T) {
	l := reconcileTestLedger(t)
	repo := reconcileRepo(t)
	work := t.TempDir()
	loose := reconcileMkdir(t, work, "loose-tree")
	if err := os.WriteFile(filepath.Join(loose, ".git"), []byte("gitdir: nowhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	owned := reconcileMkdir(t, work, "owned-tree")
	if err := os.WriteFile(filepath.Join(owned, ".git"), []byte("gitdir: nowhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reconcileMkdir(t, work, "plain-folder")
	holder := reconcileMkdir(t, repo, ".datawatch-rebase-abc")
	if err := os.Symlink(loose, filepath.Join(repo, ".datawatch-rebase-link")); err != nil {
		t.Fatal(err)
	}
	reconcileMkdir(t, repo, "src")
	registerThing(t, l, ownership.KindWorktree, rowPath(repo), rowPath(owned), ownership.EndsWhen{})
	in := reconcileInput{Ledger: l, Rows: ledgerRows(l), Places: reconcilePlacesFor(repo, work, t.TempDir())}

	got := wantedTitles(reconcileOwnership(context.Background(), in))
	want := []string{"no owner: folder " + holder, "no owner: worktree " + rowPath(loose)}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("findings = %q, want %q", got, want)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestReconcileFromTheManagerWritesFindingsThroughTheSetWriter(t *testing.T) {
	m := newManagerForPRDLLM(t)
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	orphan := reconcileMkdir(t, temp, "datawatch-orphan")
	l := reconcileTestLedger(t)
	ownership.SetDefault(l)
	w := newFakeFindings()
	SetOwnershipFindingWriter(w)
	t.Cleanup(func() {
		SetOwnershipFindingWriter(nil)
		ownership.SetDefault(nil)
	})

	m.ReconcileOwnership()
	m.ReconcileOwnership()
	if want := []string{"no owner: folder " + orphan}; !slices.Equal(w.created, want) {
		t.Fatalf("the writer made %q, want %q", w.created, want)
	}

	if err := os.MkdirAll(defaultWorktreeDir(m.dataDir), 0o700); err != nil {
		t.Fatal(err)
	}
	tree := reconcileMkdir(t, defaultWorktreeDir(m.dataDir), "loose-tree")
	if err := os.WriteFile(filepath.Join(tree, ".git"), []byte("gitdir: nowhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.ReconcileOwnership()
	if !slices.Contains(w.created, "no owner: worktree "+rowPath(tree)) {
		t.Errorf("the default work root was not looked at: %q", w.created)
	}

	ownership.SetDefault(nil)
	reconcileMkdir(t, temp, "datawatch-no-ledger")
	m.ReconcileOwnership()
	if len(w.created) != 2 {
		t.Errorf("a finding was written with no ledger: %q", w.created)
	}

	ownership.SetDefault(l)
	SetOwnershipFindingWriter(nil)
	other := reconcileMkdir(t, temp, "datawatch-other")
	m.ReconcileOwnership()
	if slices.Contains(w.created, "no owner: folder "+other) {
		t.Error("a finding was written with no writer set")
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestPublishFindingsKeepsGoingAndReportsWhatFailed(t *testing.T) {
	w := newFakeFindings()
	ours := []string{
		"no owner: folder /old",
		"owner ended, not removed: folder /ended",
		"3 folder made before the ledger have no row",
		"2 cache ended, not removed (removal is off): list them with the ledger command",
	}
	for _, title := range ours {
		w.open[title] = OwnershipFinding{Title: title}
	}
	w.open["a finding someone else raised"] = OwnershipFinding{Title: "a finding someone else raised"}
	if err := publishFindings(w, []OwnershipFinding{{Title: "no owner: folder /new"}}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(w.closed)
	want := slices.Clone(ours)
	slices.Sort(want)
	if !slices.Equal(w.closed, want) {
		t.Errorf("closed %q, want %q: only datawatch's own titles are closed", w.closed, want)
	}
	if _, ok := w.open["a finding someone else raised"]; !ok {
		t.Error("another finding was closed")
	}
	w.open["no owner: folder /stuck"] = OwnershipFinding{Title: "no owner: folder /stuck"}
	w.closeErr = errors.New("store locked")
	if err := publishFindings(w, nil); err == nil || !strings.Contains(err.Error(), "store locked") {
		t.Errorf("a refused close gave %v", err)
	}
	w.openErr = errors.New("store unavailable")
	if err := publishFindings(w, nil); err == nil || !strings.Contains(err.Error(), "store unavailable") {
		t.Errorf("an unreadable store gave %v", err)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestReconcileSlowPartRunsLessOftenAfterASlowPass(t *testing.T) {
	now := time.Now()
	noteSlowPass(now, 2*time.Second, true)
	t.Cleanup(func() { noteSlowPass(now, 0, false) })
	if slowPartDue(now.Add(time.Minute)) {
		t.Error("the slow part ran again a minute after a slow pass")
	}
	if !slowPartDue(now.Add(slowPassEvery + time.Second)) {
		t.Error("the slow part did not run after its wait")
	}
	noteSlowPass(now.Add(time.Hour), 2*time.Second, false)
	if !slowPartDue(now.Add(slowPassEvery + time.Second)) {
		t.Error("a pass that read no remote moved the time of the last read")
	}
	noteSlowPass(now, time.Millisecond, true)
	if !slowPartDue(now.Add(time.Second)) {
		t.Error("a quick pass still held the slow part back")
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestLedgerSinceIsTheEarliestRowOrTheFallback(t *testing.T) {
	fallback := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	early := ownership.Row{CreatedAt: fallback.Add(-48 * time.Hour)}
	late := ownership.Row{CreatedAt: fallback.Add(48 * time.Hour)}
	if got := ledgerSince(nil, fallback); !got.Equal(fallback) {
		t.Errorf("no rows: %v", got)
	}
	if got := ledgerSince([]ownership.Row{late, early, late}, fallback); !got.Equal(early.CreatedAt) {
		t.Errorf("an earlier row: %v", got)
	}
	if got := ledgerSince([]ownership.Row{late}, fallback); !got.Equal(fallback) {
		t.Errorf("only a later row: %v", got)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestLedgerRepositoriesTakeTheBaseAndTheRepositoriesOfRows(t *testing.T) {
	byBranch, byPush, byTree := t.TempDir(), t.TempDir(), t.TempDir()
	aFile := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(aFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rows := func() []ownership.Row {
		return []ownership.Row{
			{Kind: ownership.KindBranch, Repository: byBranch},
			{Kind: ownership.KindBranch, Repository: byBranch},
			{Kind: ownership.KindPushedBranch, Repository: byPush},
			{Kind: ownership.KindWorktree, Repository: byTree},
			{Kind: ownership.KindWorktree, Repository: filepath.Join(byTree, "missing")},
			{Kind: ownership.KindFolder, Repository: t.TempDir()},
			{Kind: ownership.KindBranch, Repository: aFile},
		}
	}
	got := ledgerRepositories(rows, " /base ")
	if !slices.Equal(got, []string{"/base", byBranch, byPush, byTree}) {
		t.Errorf("repositories = %q", got)
	}
	if got := ledgerRepositories(nil, ""); len(got) != 0 {
		t.Errorf("nothing known gave %q", got)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestReconcileNeverReportsTheDaemonItselfAndSeesMergeScratch(t *testing.T) {
	l := reconcileTestLedger(t)
	repo := reconcileRepo(t)
	temp := t.TempDir()
	mine := reconcileMkdir(t, temp, "datawatch-mine")
	registerThing(t, l, ownership.KindFolder, "", mine, ownership.EndsWhen{})
	scratch := reconcileMkdir(t, temp, mergeScratchPrefix+"run1-x")
	registerThing(t, l, ownership.KindFolder, "", scratch, ownership.EndsWhen{})
	pid, started, _ := startChildIn(t, scratch)
	t.Chdir(mine)
	in := reconcileInput{Ledger: l, Rows: ledgerRows(l), Places: reconcilePlacesFor(repo, t.TempDir(), temp)}

	want := []string{"no owner: process " + strconv.Itoa(pid) + " " + started}
	if got := wantedTitles(reconcileOwnership(context.Background(), in)); !slices.Equal(got, want) {
		t.Fatalf("findings = %q, want %q", got, want)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestReconcileKnowsFolderRowsByEveryNameTheyAreWrittenUnder(t *testing.T) {
	l := reconcileTestLedger(t)
	repo := reconcileRepo(t)
	real := t.TempDir()
	viaLink := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, viaLink); err != nil {
		t.Fatal(err)
	}
	byRepo := reconcileMkdir(t, real, "datawatch-by-repo")
	byRealPath := reconcileMkdir(t, real, "datawatch-by-real-path")
	reconcileMkdir(t, real, "datawatch-nobody")
	reconcileMkdir(t, real, "datawatch-by-raw-path")
	registerThing(t, l, ownership.KindFolder, rowPath(repo), byRepo, ownership.EndsWhen{})
	registerThing(t, l, ownership.KindFolder, "", byRealPath, ownership.EndsWhen{})
	registerThing(t, l, ownership.KindFolder, "", filepath.Join(viaLink, "datawatch-by-raw-path"), ownership.EndsWhen{})
	in := reconcileInput{Ledger: l, Rows: ledgerRows(l), Places: reconcilePlacesFor(repo, t.TempDir(), viaLink)}

	got := wantedTitles(reconcileOwnership(context.Background(), in))
	want := []string{"no owner: folder " + filepath.Join(viaLink, "datawatch-nobody")}
	if !slices.Equal(got, want) {
		t.Fatalf("findings = %q, want %q", got, want)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestReconcileReportsAWorkTreeOnceNotItsLink(t *testing.T) {
	l := reconcileTestLedger(t)
	repo := reconcileRepo(t)
	work := t.TempDir()
	tree := reconcileMkdir(t, work, "tree")
	if err := os.WriteFile(filepath.Join(tree, ".git"), []byte("gitdir: nowhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(tree, filepath.Join(work, "alias")); err != nil {
		t.Fatal(err)
	}
	in := reconcileInput{Ledger: l, Places: reconcilePlacesFor(repo, work, t.TempDir())}
	want := []string{"no owner: worktree " + rowPath(tree)}
	if got := wantedTitles(reconcileOwnership(context.Background(), in)); !slices.Equal(got, want) {
		t.Fatalf("findings = %q, want %q", got, want)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestPublishFindingsReportsAFindingThatCouldNotBeWritten(t *testing.T) {
	w := newFakeFindings()
	w.raiseErr = errors.New("disk full")
	if err := publishFindings(w, []OwnershipFinding{{Title: "no owner: folder /x"}}); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Errorf("a refused write gave %v", err)
	}
}

func wireReconcileFixture(t *testing.T) (w *fakeFindings, orphan string) {
	t.Helper()
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	orphan = reconcileMkdir(t, temp, "datawatch-orphan")
	ownership.SetDefault(reconcileTestLedger(t))
	w = newFakeFindings()
	w.notify = make(chan struct{}, 4)
	SetOwnershipFindingWriter(w)
	t.Cleanup(func() {
		SetOwnershipFindingWriter(nil)
		ownership.SetDefault(nil)
	})
	return w, orphan
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestEachTriageTickReconcilesOwnership(t *testing.T) {
	h := newTriageHarness(t, 1, 10)
	w, orphan := wireReconcileFixture(t)

	h.h.c.triagePass()
	if want := []string{"no owner: folder " + orphan}; !slices.Equal(w.created, want) {
		t.Fatalf("after a tick the writer made %q, want %q", w.created, want)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestDaemonStartReconcilesOwnership(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	dir, err := os.MkdirTemp("", "reconcile-start-")
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(dir, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	w, orphan := wireReconcileFixture(t)
	m.Start(context.Background())
	t.Cleanup(func() {
		m.Stop()
		_ = os.RemoveAll(dir)
	})

	select {
	case <-w.notify:
	case <-time.After(30 * time.Second):
		t.Fatal("the daemon start made no ownership finding")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if want := []string{"no owner: folder " + orphan}; !slices.Equal(w.created, want) {
		t.Errorf("the writer made %q, want %q", w.created, want)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestEndedSummaryListsTheFirstRowsAndCountsTheRest(t *testing.T) {
	l := reconcileTestLedger(t)
	repo := reconcileRepo(t)
	temp := t.TempDir()
	for i := 0; i < 22; i++ {
		r := registerThing(t, l, ownership.KindCache, "", reconcileMkdir(t, temp, "datawatch-cache-"+strconv.Itoa(i)), ownership.EndsWhen{})
		if _, err := l.End(r.ID); err != nil {
			t.Fatal(err)
		}
	}
	in := reconcileInput{Ledger: l, Rows: ledgerRows(l), Places: reconcilePlacesFor(repo, t.TempDir(), t.TempDir())}

	res := reconcileOwnership(context.Background(), in)
	if len(res.Wanted) != 1 || res.Wanted[0].Title != "22 cache ended, not removed (removal is off): list them with the ledger command" {
		t.Fatalf("findings = %+v", res.Wanted)
	}
	body := res.Wanted[0].Body
	if got := strings.Count(body, "own-"); got != 20 || !strings.HasSuffix(body, "and 2 more") {
		t.Errorf("the body lists %d rows and ends %q", got, body[max(0, len(body)-20):])
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestPastEndNeedsAnEndedRowWithAnEndTime(t *testing.T) {
	now := time.Now()
	ended := now.Add(-time.Hour)
	for _, c := range []struct {
		name string
		row  ownership.Row
		want bool
	}{
		{"alive", ownership.Row{State: ownership.StateAlive, EndedAt: &ended, EndsWhen: ownership.EndsWhen{Rule: ownership.EndsWithOwner}}, false},
		{"kept as work", ownership.Row{State: ownership.StateKeep, EndedAt: &ended, EndsWhen: ownership.EndsWhen{Rule: ownership.EndsWithOwner}}, false},
		{"ended with no time", ownership.Row{State: ownership.StateEnded, EndsWhen: ownership.EndsWhen{Rule: ownership.EndsDaysAfterOwner, Days: 1}}, false},
		{"ended with the owner", ownership.Row{State: ownership.StateEnded, EndedAt: &ended, EndsWhen: ownership.EndsWhen{Rule: ownership.EndsWithOwner}}, true},
		{"days not yet passed", ownership.Row{State: ownership.StateEnded, EndedAt: &ended, EndsWhen: ownership.EndsWhen{Rule: ownership.EndsDaysAfterOwner, Days: 1}}, false},
		{"days passed", ownership.Row{State: ownership.StateEnded, EndedAt: &ended, EndsWhen: ownership.EndsWhen{Rule: ownership.EndsDaysAfterOwner, Days: 1}}, true},
		{"until released", ownership.Row{State: ownership.StateEnded, EndedAt: &ended, EndsWhen: ownership.EndsWhen{Rule: ownership.EndsOnRelease}}, false},
	} {
		at := now
		if c.name == "days passed" {
			at = now.AddDate(0, 0, 2)
		}
		if got := pastEnd(c.row, at); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestReconcileReadsTheRemoteOnlyForOpenPushedBranchRows(t *testing.T) {
	l := reconcileTestLedger(t)
	repo := reconcileRepo(t)
	remote := t.TempDir()
	reconcileGit(t, remote, "init", "-q", "--bare", "-b", "main")
	reconcileGit(t, repo, "remote", "add", "origin", remote)
	places := reconcilePlacesFor(repo, t.TempDir(), t.TempDir())
	places.SlowDue = true
	read := func() bool {
		return reconcileOwnership(context.Background(), reconcileInput{Ledger: l, Rows: ledgerRows(l), Places: places}).Remote
	}

	registerThing(t, l, ownership.KindBranch, rowPath(repo), "origin/local", ownership.EndsWhen{})
	if read() {
		t.Error("the remote was read for a repository with no pushed-branch row")
	}
	closed := registerThing(t, l, ownership.KindPushedBranch, rowPath(repo), "origin/automaton/done", ownership.EndsWhen{})
	if _, err := l.NeverMade(closed.ID); err != nil {
		t.Fatal(err)
	}
	if read() {
		t.Error("the remote was read for a row that is already closed")
	}
	registerThing(t, l, ownership.KindPushedBranch, rowPath(repo), "origin/automaton/open", ownership.EndsWhen{})
	if !read() {
		t.Error("the remote was not read for an open pushed-branch row")
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestReconcileKeepsAFolderRowWhoseHoldersCannotBeRead(t *testing.T) {
	was := folderLiveness
	folderLiveness = func(string) (held, known bool) { return false, false }
	t.Cleanup(func() { folderLiveness = was })
	l := reconcileTestLedger(t)
	repo := reconcileRepo(t)
	temp := t.TempDir()
	row := registerThing(t, l, ownership.KindFolder, "", reconcileMkdir(t, temp, "datawatch-unknown"), ownership.EndsWhen{})
	in := reconcileInput{Ledger: l, Rows: ledgerRows(l), Places: reconcilePlacesFor(repo, t.TempDir(), temp)}
	in.Places.DaemonStart = time.Now().Add(time.Hour)

	reconcileOwnership(context.Background(), in)
	if got := rowState(t, l, row.ID); got.State != ownership.StateAlive {
		t.Errorf("a folder whose holders cannot be read: %s, want alive", got.State)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestReconcileSkipsTheSlowScanBetweenItsTurnsButStillSettlesRows(t *testing.T) {
	l := reconcileTestLedger(t)
	repo := reconcileRepo(t, "automaton/orphan")
	temp := t.TempDir()
	reconcileMkdir(t, temp, "datawatch-orphan")
	gone := registerThing(t, l, ownership.KindFolder, "", filepath.Join(temp, "datawatch-gone"), ownership.EndsWhen{})
	in := reconcileInput{Ledger: l, Rows: ledgerRows(l), Places: reconcilePlacesFor(repo, t.TempDir(), temp)}
	in.Places.SlowDue = false

	res := reconcileOwnership(context.Background(), in)
	if res.Scanned || len(res.Wanted) != 0 {
		t.Errorf("scanned %v, findings %q", res.Scanned, wantedTitles(res))
	}
	if got := rowState(t, l, gone.ID); got.State != ownership.StateRemoved {
		t.Errorf("a row whose folder is gone is %s between slow scans", got.State)
	}
	in.Places.SlowDue = true
	if res := reconcileOwnership(context.Background(), in); !res.Scanned || len(res.Wanted) != 2 {
		t.Errorf("on its turn: scanned %v, findings %q", res.Scanned, wantedTitles(res))
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestFindingsStayOpenOnATickThatDidNotScan(t *testing.T) {
	m := newManagerForPRDLLM(t)
	w, _ := wireReconcileFixture(t)
	w.open["no owner: folder /earlier"] = OwnershipFinding{Title: "no owner: folder /earlier"}
	now := time.Now()
	noteSlowPass(now, 2*time.Second, true)
	t.Cleanup(func() { noteSlowPass(now, 0, false) })

	m.ReconcileOwnership()
	if len(w.closed) != 0 || len(w.created) != 0 {
		t.Errorf("a tick between slow scans closed %q and made %q", w.closed, w.created)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestAClosedRowDoesNotOwnWhatIsStillThere(t *testing.T) {
	l := reconcileTestLedger(t)
	repo := reconcileRepo(t)
	temp := t.TempDir()
	left := reconcileMkdir(t, temp, "datawatch-left")
	row := registerThing(t, l, ownership.KindFolder, "", left, ownership.EndsWhen{})
	if _, err := l.NeverMade(row.ID); err != nil {
		t.Fatal(err)
	}
	in := reconcileInput{Ledger: l, Rows: ledgerRows(l), Places: reconcilePlacesFor(repo, t.TempDir(), temp)}

	if got, want := wantedTitles(reconcileOwnership(context.Background(), in)), []string{"no owner: folder " + left}; !slices.Equal(got, want) {
		t.Fatalf("findings = %q, want %q", got, want)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestASlowScanFromTheManagerHoldsTheNextOneBack(t *testing.T) {
	m := newManagerForPRDLLM(t)
	wireReconcileFixture(t)
	base := time.Now()
	noteSlowPass(base.Add(-24*time.Hour), 0, true)
	calls := 0
	was := reconcileNow
	reconcileNow = func() time.Time {
		calls++
		return base.Add(time.Duration(calls-1) * 2 * time.Second)
	}
	t.Cleanup(func() {
		reconcileNow = was
		noteSlowPass(base, 0, false)
	})

	m.ReconcileOwnership()
	if slowPartDue(base.Add(time.Minute)) {
		t.Error("the slow scan ran again a minute after a scan that took two seconds")
	}
	if !slowPartDue(base.Add(slowPassEvery + time.Second)) {
		t.Error("the slow scan did not run after its wait")
	}
}

type listingLedger struct{ rows []ownership.Row }

func (g listingLedger) All() []ownership.Row { return g.rows }

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestRowListerUsesALedgerThatCanListItsRows(t *testing.T) {
	if got := rowLister(listingLedger{rows: []ownership.Row{{Name: "a"}}}); got == nil || len(got()) != 1 {
		t.Error("a ledger that lists its rows was not used")
	}
	if got := rowLister(struct{}{}); got != nil {
		t.Error("a ledger that cannot list its rows got a lister")
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestReconcileReadsPlacesThatCannotBeRead(t *testing.T) {
	l := reconcileTestLedger(t)
	repo := reconcileRepo(t)
	missing := filepath.Join(t.TempDir(), "no-such-folder")
	places := reconcilePlacesFor(repo, missing, missing)
	was := processTable
	processTable = missing
	t.Cleanup(func() { processTable = was })

	res := reconcileOwnership(context.Background(), reconcileInput{Ledger: l, Rows: ledgerRows(l), Places: places})
	if len(res.Wanted) != 0 {
		t.Errorf("findings from places that are not there: %q", wantedTitles(res))
	}
	if got := unownedFolders(rowIndex{ledger: l}, nil, missing, []string{"datawatch-"}, "", func(time.Time) bool { return false }); got != nil {
		t.Errorf("a folder that cannot be listed gave %v", got)
	}
	if got := unownedProcesses(rowIndex{ledger: l}, missing); got != nil {
		t.Errorf("a process table that cannot be read gave %v", got)
	}
	if inDatawatchScratch("not-absolute", "/tmp") {
		t.Error("a relative working folder counted as scratch")
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestReconcileLooksForProcessesUnderATempRootThatIsNotThere(t *testing.T) {
	l := reconcileTestLedger(t)
	missing := filepath.Join(t.TempDir(), "no-such-folder")
	if got := unownedProcesses(rowIndex{ledger: l}, missing); len(got) != 0 {
		t.Errorf("processes found under a temp root that is not there: %v", got)
	}
}

// Source: docs/howto/automaton-worktree-cleanup.md, "What the ownership pass finds": the pass reads every row of the ledger.
func TestRowListerReadsTheRealLedger(t *testing.T) {
	ledger, err := ownership.Open(t.TempDir(), nil, ownership.Options{})
	if err != nil {
		t.Fatal(err)
	}
	registered, err := ledger.Register(ownership.Row{Kind: ownership.KindFolder, Name: "/a", Owner: ownership.Ref{Level: ownership.LevelProduct, ID: "row-lister-test"}, EndsWhen: ownership.EndsWhen{Rule: ownership.EndsWithOwner}})
	if err != nil {
		t.Fatal(err)
	}
	got := rowLister(ledger)
	if got == nil {
		t.Fatal("the real ledger got no lister")
	}
	if rows := got(); len(rows) != 1 || rows[0].ID != registered.ID {
		t.Fatalf("listed %+v, want the registered row %s", rows, registered.ID)
	}
}
