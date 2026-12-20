package autonomous

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/ownership"
)

const (
	titleNoOwner         = "no owner: "
	titleEndedNotRemoved = "owner ended, not removed: "
	mergeScratchPrefix   = "dw-merge-"
	rebaseHolderPrefix   = ".datawatch-rebase-"
	slowPassLimit        = time.Second
	slowPassEvery        = 10 * time.Minute
	summaryBodyRows      = 20
)

var (
	oldThingsTitle   = regexp.MustCompile(`^\d+ \S+ made before the ledger have no row$`)
	endedKeptSummary = regexp.MustCompile(`^\d+ \S+ ended, not removed \(removal is off\): list them with the ledger command$`)
)

type OwnershipFinding struct {
	Repository string
	Title      string
	Body       string
}

func (f OwnershipFinding) ours() bool {
	return strings.HasPrefix(f.Title, titleNoOwner) || strings.HasPrefix(f.Title, titleEndedNotRemoved) ||
		oldThingsTitle.MatchString(f.Title) || endedKeptSummary.MatchString(f.Title)
}

type OwnershipFindingWriter interface {
	Open() ([]OwnershipFinding, error)
	Raise(f OwnershipFinding) error
	Close(f OwnershipFinding) error
}

type findingWriterBox struct{ w OwnershipFindingWriter }

var ownershipFindings atomic.Pointer[findingWriterBox]

func SetOwnershipFindingWriter(w OwnershipFindingWriter) {
	if w == nil {
		ownershipFindings.Store(nil)
		return
	}
	ownershipFindings.Store(&findingWriterBox{w: w})
}

type reconcilePlaces struct {
	Repos       []string
	WorkRoot    string
	TempRoot    string
	DaemonStart time.Time
	Now         time.Time
	CleanupMode string
	SlowDue     bool
}

type reconcileInput struct {
	Ledger *ownership.Ledger
	Rows   func() []ownership.Row
	Places reconcilePlaces
}

type reconcileResult struct {
	Wanted  []OwnershipFinding
	Settled []string
	Ended   []string
	Old     map[ownership.Kind][]string
	Remote  bool
	Scanned bool
}

type reconcileThing struct {
	Kind       ownership.Kind
	Name       string
	Repository string
	Old        bool
}

var folderLiveness = cacheFolderLiveness

var removableKinds = []ownership.Kind{ownership.KindWorktree, ownership.KindBranch, ownership.KindFolder}

var reconcileSlow struct {
	mu    sync.Mutex
	last  time.Time
	every time.Duration
}

func slowPartDue(now time.Time) bool {
	reconcileSlow.mu.Lock()
	defer reconcileSlow.mu.Unlock()
	return now.Sub(reconcileSlow.last) >= reconcileSlow.every
}

func noteSlowPass(now time.Time, took time.Duration, remote bool) {
	reconcileSlow.mu.Lock()
	defer reconcileSlow.mu.Unlock()
	if remote {
		reconcileSlow.last = now
	}
	reconcileSlow.every = 0
	if took > slowPassLimit {
		reconcileSlow.every = slowPassEvery
	}
}

func (m *Manager) ReconcileOwnership() {
	l := ownership.Default()
	if l == nil {
		return
	}
	m.mu.Lock()
	base, wtDir := m.cfg.WorktreeBaseRepo, m.cfg.WorktreeDir
	mode := m.cfg.Automation.EffectiveCleanupMode()
	m.mu.Unlock()
	if strings.TrimSpace(wtDir) == "" {
		wtDir = defaultWorktreeDir(m.dataDir)
	}
	rows := rowLister(l)
	now := reconcileNow()
	places := reconcilePlaces{
		Repos: ledgerRepositories(rows, base), WorkRoot: wtDir, TempRoot: os.TempDir(),
		DaemonStart: daemonStartedAt, Now: now, CleanupMode: mode, SlowDue: slowPartDue(now),
	}
	ctx, cancel := context.WithTimeout(context.Background(), worktreeCleanupPassTimeout)
	defer cancel()
	res := reconcileOwnership(ctx, reconcileInput{Ledger: l, Rows: rows, Places: places})
	noteSlowPass(now, reconcileNow().Sub(now), res.Scanned)
	box := ownershipFindings.Load()
	if box == nil || !res.Scanned {
		return
	}
	if err := publishFindings(box.w, res.Wanted); err != nil {
		log.Printf("[autonomous] ownership reconcile: findings: %v", err)
	}
}

var (
	daemonStartedAt = time.Now()
	reconcileNow    = time.Now
)

func ledgerRepositories(rows func() []ownership.Row, base string) []string {
	var repos []string
	add := func(r string) {
		if r = strings.TrimSpace(r); r != "" && !slices.Contains(repos, r) {
			repos = append(repos, r)
		}
	}
	add(base)
	if rows == nil {
		return repos
	}
	for _, r := range rows() {
		switch r.Kind {
		case ownership.KindBranch, ownership.KindWorktree, ownership.KindPushedBranch:
			if st, err := os.Stat(r.Repository); err == nil && st.IsDir() {
				add(r.Repository)
			}
		}
	}
	return repos
}

func publishFindings(w OwnershipFindingWriter, wanted []OwnershipFinding) error {
	open, err := w.Open()
	if err != nil {
		return err
	}
	want := map[string]bool{}
	var errs []error
	for _, f := range wanted {
		want[f.Title] = true
		if err := w.Raise(f); err != nil {
			errs = append(errs, err)
		}
	}
	for _, f := range open {
		if f.ours() && !want[f.Title] {
			if err := w.Close(f); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func reconcileOwnership(ctx context.Context, in reconcileInput) reconcileResult {
	p, l := in.Places, in.Ledger
	res := reconcileResult{Old: map[ownership.Kind][]string{}}
	var rows []ownership.Row
	if in.Rows != nil {
		rows = in.Rows()
	}
	since := ledgerSince(rows, p.DaemonStart)
	remote := remotePushedBranches(ctx, rows, p)
	res.Remote = len(remote) > 0
	res.Scanned = p.SlowDue
	for _, r := range rows {
		if r.State != ownership.StateAlive && r.State != ownership.StateEnded {
			continue
		}
		if rowGone(ctx, r, remote) {
			markRowRemoved(l, r, "", "gone")
			res.Settled = append(res.Settled, r.ID)
			continue
		}
		if r.State == ownership.StateAlive && endsWithRestart(r, p) {
			markRowEnded(l, r)
			res.Ended = append(res.Ended, r.ID)
		}
	}
	kept := map[ownership.Kind][]ownership.Row{}
	for _, r := range rows {
		if pastEnd(r, p.Now) && !slices.Contains(res.Settled, r.ID) {
			if slices.Contains(removableKinds, r.Kind) && p.CleanupMode == config.CleanupModeOn {
				res.Wanted = append(res.Wanted, OwnershipFinding{Repository: r.Repository,
					Title: titleEndedNotRemoved + string(r.Kind) + " " + r.Name,
					Body:  "The owner of this " + string(r.Kind) + " has ended and the " + string(r.Kind) + " is still there. Ledger row " + r.ID + "."})
				continue
			}
			kept[r.Kind] = append(kept[r.Kind], r)
		}
	}
	for _, kind := range sortedKinds(kept) {
		res.Wanted = append(res.Wanted, endedKeptSummaryFinding(kind, kept[kind]))
	}
	idx := newRowIndex(l, rows, in.Rows != nil)
	for _, t := range unownedThings(ctx, idx, p, since) {
		if t.Old {
			res.Old[t.Kind] = append(res.Old[t.Kind], t.Name)
			continue
		}
		res.Wanted = append(res.Wanted, OwnershipFinding{Repository: t.Repository,
			Title: titleNoOwner + string(t.Kind) + " " + t.Name,
			Body:  "Datawatch made or runs this " + string(t.Kind) + " and the ownership ledger has no row for it. Nothing is removed."})
	}
	for _, kind := range sortedKinds(res.Old) {
		names := res.Old[kind]
		for _, n := range names {
			log.Printf("[autonomous] ownership reconcile: %s made before the ledger has no row: %s", kind, n)
		}
		res.Wanted = append(res.Wanted, OwnershipFinding{
			Title: fmt.Sprintf("%d %s made before the ledger have no row", len(names), kind),
			Body:  "They are listed one line each in the daemon log. Nothing is removed.",
		})
	}
	return res
}

func ledgerSince(rows []ownership.Row, fallback time.Time) time.Time {
	since := fallback
	for _, r := range rows {
		if r.CreatedAt.Before(since) {
			since = r.CreatedAt
		}
	}
	return since
}

type rowIndex struct {
	ledger  *ownership.Ledger
	named   map[string]bool
	indexed bool
}

func rowKey(kind ownership.Kind, repository, name string) string {
	return string(kind) + "\x00" + repository + "\x00" + name
}

func newRowIndex(l *ownership.Ledger, rows []ownership.Row, indexed bool) rowIndex {
	idx := rowIndex{ledger: l, named: make(map[string]bool, len(rows)), indexed: indexed}
	for _, r := range rows {
		if r.State != ownership.StateRemoved {
			idx.named[rowKey(r.Kind, r.Repository, r.Name)] = true
		}
	}
	return idx
}

func (x rowIndex) has(kind ownership.Kind, repository, name string) bool {
	if x.indexed {
		return x.named[rowKey(kind, repository, name)]
	}
	return len(x.ledger.Named(kind, repository, name)) > 0
}

func sortedKinds[V any](m map[ownership.Kind]V) []ownership.Kind {
	kinds := make([]ownership.Kind, 0, len(m))
	for k := range m {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	return kinds
}

func endedKeptSummaryFinding(kind ownership.Kind, rows []ownership.Row) OwnershipFinding {
	var ids []string
	for _, r := range rows[:min(len(rows), summaryBodyRows)] {
		ids = append(ids, r.ID+" "+r.Name)
	}
	body := "These rows are ended and the thing is still there. Removal is off for this kind, so nothing removes them. " +
		"Their ledger records are the files named by these ids in the ownership folder of the data folder:\n" + strings.Join(ids, "\n")
	if len(rows) > summaryBodyRows {
		body += fmt.Sprintf("\nand %d more", len(rows)-summaryBodyRows)
	}
	return OwnershipFinding{Title: fmt.Sprintf("%d %s ended, not removed (removal is off): list them with the ledger command", len(rows), kind), Body: body}
}

func pastEnd(r ownership.Row, now time.Time) bool {
	if r.State != ownership.StateEnded || r.EndedAt == nil {
		return false
	}
	switch r.EndsWhen.Rule {
	case ownership.EndsOnRelease:
		return false
	case ownership.EndsDaysAfterOwner:
		return now.After(r.EndedAt.AddDate(0, 0, r.EndsWhen.Days))
	}
	return true
}

func endsWithRestart(r ownership.Row, p reconcilePlaces) bool {
	if r.Kind != ownership.KindFolder || !r.CreatedAt.Before(p.DaemonStart) {
		return false
	}
	held, known := folderLiveness(r.Name)
	return known && !held
}

func rowGone(ctx context.Context, r ownership.Row, remote map[string]map[string]bool) bool {
	switch r.Kind {
	case ownership.KindBranch, ownership.KindWorktree:
		return rowThingGone(ctx, r.Kind, r.Repository, r.Name)
	case ownership.KindFolder, ownership.KindCache:
		_, err := os.Lstat(r.Name)
		return errors.Is(err, os.ErrNotExist)
	case ownership.KindProcess:
		pid, was, _ := strings.Cut(r.Name, " ")
		n, err := strconv.Atoi(pid)
		if err != nil {
			return false
		}
		_, now, ok := ProcessStat(n)
		return !ok || now != was
	case ownership.KindPushedBranch:
		heads, read := remote[r.Repository+"\x00"+remoteOf(r.Name)]
		return read && !heads[branchOf(r.Name)]
	}
	return false
}

func remoteOf(name string) string { r, _, _ := strings.Cut(name, "/"); return r }

func branchOf(name string) string { _, b, _ := strings.Cut(name, "/"); return b }

func remotePushedBranches(ctx context.Context, rows []ownership.Row, p reconcilePlaces) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	if !p.SlowDue {
		return out
	}
	asked := map[string]bool{}
	for _, r := range rows {
		if r.Kind != ownership.KindPushedBranch || (r.State != ownership.StateAlive && r.State != ownership.StateEnded) {
			continue
		}
		key := r.Repository + "\x00" + remoteOf(r.Name)
		if asked[key] {
			continue
		}
		asked[key] = true
		text, err := runGitInCtx(ctx, r.Repository, "ls-remote", "--heads", remoteOf(r.Name))
		if err != nil {
			continue
		}
		heads := map[string]bool{}
		for _, line := range strings.Split(text, "\n") {
			if _, ref, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok {
				heads[strings.TrimPrefix(ref, "refs/heads/")] = true
			}
		}
		out[key] = heads
	}
	return out
}

func unownedThings(ctx context.Context, l rowIndex, p reconcilePlaces, since time.Time) []reconcileThing {
	var out []reconcileThing
	if !p.SlowDue {
		return nil
	}
	old := func(t time.Time) bool { return t.Before(since) }
	repoKeys := make([]string, 0, len(p.Repos))
	for _, repo := range p.Repos {
		key := rowPath(repo)
		repoKeys = append(repoKeys, key)
		text, err := runGitInCtx(ctx, repo, "for-each-ref", "--format=%(refname:short)\t%(committerdate:unix)", "refs/heads/"+automatonBranchPrefix)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(text, "\n") {
			name, stamp, ok := strings.Cut(strings.TrimSpace(line), "\t")
			if !ok || l.has(ownership.KindBranch, key, name) {
				continue
			}
			secs, _ := strconv.ParseInt(stamp, 10, 64)
			out = append(out, reconcileThing{Kind: ownership.KindBranch, Name: name, Repository: key, Old: old(time.Unix(secs, 0))})
		}
		out = append(out, unownedFolders(l, repoKeys, repo, []string{rebaseHolderPrefix}, key, old)...)
	}
	out = append(out, unownedWorktrees(l, repoKeys, p.WorkRoot, old)...)
	out = append(out, unownedFolders(l, repoKeys, p.TempRoot, []string{daemonTempPrefix, mergeScratchPrefix}, "", old)...)
	out = append(out, unownedProcesses(l, p.TempRoot)...)
	return out
}

func hasFolderRow(l rowIndex, repoKeys []string, path string) bool {
	for _, candidate := range []string{path, rowPath(path)} {
		if l.has(ownership.KindFolder, "", candidate) {
			return true
		}
		for _, key := range repoKeys {
			if l.has(ownership.KindFolder, key, candidate) {
				return true
			}
		}
	}
	return false
}

func rowLister(ledger any) func() []ownership.Row {
	if lister, ok := ledger.(interface{ All() []ownership.Row }); ok {
		return lister.All
	}
	return nil
}

func unownedFolders(l rowIndex, repoKeys []string, dir string, prefixes []string, repository string, old func(time.Time) bool) []reconcileThing {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []reconcileThing
	for _, e := range entries {
		if !slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(e.Name(), p) }) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || hasFolderRow(l, repoKeys, path) {
			continue
		}
		out = append(out, reconcileThing{Kind: ownership.KindFolder, Name: path, Repository: repository, Old: old(info.ModTime())})
	}
	return out
}

func unownedWorktrees(l rowIndex, repoKeys []string, root string, old func(time.Time) bool) []reconcileThing {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []reconcileThing
	for _, e := range entries {
		path := filepath.Join(root, e.Name())
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			continue
		}
		if _, err := os.Lstat(filepath.Join(path, ".git")); err != nil {
			continue
		}
		if slices.ContainsFunc(repoKeys, func(k string) bool { return l.has(ownership.KindWorktree, k, rowPath(path)) }) {
			continue
		}
		out = append(out, reconcileThing{Kind: ownership.KindWorktree, Name: rowPath(path), Old: old(info.ModTime())})
	}
	return out
}

func unownedProcesses(l rowIndex, tempRoot string) []reconcileThing {
	entries, err := os.ReadDir(processTable)
	if err != nil {
		return nil
	}
	root, err := filepath.EvalSymlinks(tempRoot)
	if err != nil {
		root = filepath.Clean(tempRoot)
	}
	var out []reconcileThing
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		cwd, err := os.Readlink(filepath.Join(processTable, e.Name(), "cwd"))
		if err != nil || !inDatawatchScratch(cwd, root) {
			continue
		}
		_, started, ok := ProcessStat(pid)
		if !ok {
			continue
		}
		name := fmt.Sprintf("%d %s", pid, started)
		if !l.has(ownership.KindProcess, "", name) {
			out = append(out, reconcileThing{Kind: ownership.KindProcess, Name: name})
		}
	}
	return out
}

func inDatawatchScratch(cwd, tempRoot string) bool {
	rel, err := filepath.Rel(tempRoot, cwd)
	if err != nil {
		return false
	}
	first, _, _ := strings.Cut(rel, string(filepath.Separator))
	return strings.HasPrefix(first, daemonTempPrefix) || strings.HasPrefix(first, mergeScratchPrefix)
}
