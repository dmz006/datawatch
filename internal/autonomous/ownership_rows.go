// Record only: nothing here removes anything, and a ledger error is logged and dropped.
package autonomous

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dmz006/datawatch/internal/ownership"
)

// rowPath resolves the folder above p, so that a row names a worktree as git does.
func rowPath(p string) string {
	if dir, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		return filepath.Join(dir, filepath.Base(p))
	}
	return filepath.Clean(p)
}

func automatonRefs(prd *PRD) []ownership.Ref {
	refs := []ownership.Ref{{Level: ownership.LevelAutomaton, ID: prd.ID}}
	if prd.ParentPRDID != "" {
		refs = append(refs, ownership.Ref{Level: ownership.LevelAutomaton, ID: prd.ParentPRDID})
	}
	return refs
}

// ownRows is the worktree and branch rows of one Automaton and its tasks. The rows
// of an Automaton it spawned are that one's own, though Under finds them too.
func ownRows(l *ownership.Ledger, prdID string) []ownership.Row {
	self := ownership.Ref{Level: ownership.LevelAutomaton, ID: prdID}
	return slices.DeleteFunc(l.Under(self.Level, self.ID), func(r ownership.Row) bool {
		mine := r.Owner == self || (r.Owner.Level == ownership.LevelTask && len(r.Parents) > 0 && r.Parents[0] == self)
		return !mine || (r.Kind != ownership.KindWorktree && r.Kind != ownership.KindBranch)
	})
}

// rowThingGone reports true only when git and the disk both show the thing is not there.
func rowThingGone(ctx context.Context, kind ownership.Kind, repo, name string) bool {
	if kind == ownership.KindBranch {
		_, exists, err := branchTip(ctx, repo, name)
		return err == nil && !exists
	}
	if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	_, listed, err := findLinkedWorktree(ctx, repo, name)
	return err == nil && !listed
}

// registerCreation writes the rows before the worktree and branch are made. The
// returned call closes them as never made when the making failed.
func registerCreation(owner ownership.Ref, parents []ownership.Ref, place, repo, path, branch, base string) (failed func()) {
	l := ownership.Default()
	if l == nil {
		return func() {}
	}
	ctx := context.Background()
	repo, path = rowPath(repo), rowPath(path)
	commit, exists, err := branchTip(ctx, repo, branch)
	if err != nil || !exists {
		out, rerr := runGitInCtx(ctx, repo, "rev-parse", "--verify", "--quiet", base+"^{commit}")
		if commit = ""; rerr == nil {
			commit = strings.TrimSpace(out)
		}
	}
	var made []ownership.Row
	for _, thing := range []struct {
		kind ownership.Kind
		name string
	}{{ownership.KindWorktree, path}, {ownership.KindBranch, branch}} {
		recorded := false
		for _, r := range l.Named(thing.kind, repo, thing.name) {
			if rowThingGone(ctx, r.Kind, repo, r.Name) {
				markRowRemoved(l, r, "", "gone before it was made again")
				continue
			}
			recorded = true
		}
		if recorded {
			continue
		}
		r, err := l.Register(ownership.Row{
			Kind: thing.kind, Name: thing.name, Repository: repo,
			Owner: owner, Parents: parents,
			EndsWhen:  ownership.EndsWhen{Rule: ownership.EndsWithOwner},
			CreatedBy: ownership.Creator{Place: place, Actor: "autonomous"},
			Evidence:  ownership.Evidence{Commit: commit},
		})
		if err != nil {
			log.Printf("[autonomous] ownership: register %s %s: %v", thing.kind, thing.name, err)
			continue
		}
		made = append(made, r)
	}
	return func() {
		for _, r := range made {
			// A failed `worktree add` can still have made one of the two.
			if r.Kind == ownership.KindBranch && !rowThingGone(ctx, r.Kind, repo, r.Name) {
				continue
			}
			if r.Kind == ownership.KindWorktree {
				if _, listed, err := findLinkedWorktree(ctx, repo, r.Name); err != nil || listed {
					continue
				}
			}
			if _, err := l.NeverMade(r.ID); err != nil {
				log.Printf("[autonomous] ownership: close %s: %v", r.ID, err)
			}
		}
	}
}

func markRowEnded(l *ownership.Ledger, r ownership.Row) {
	if _, err := l.End(r.ID); err != nil {
		log.Printf("[autonomous] ownership: end %s: %v", r.ID, err)
	}
}

func markRowRemoved(l *ownership.Ledger, r ownership.Row, tip, reason string) {
	if r.State == ownership.StateRemoved {
		return
	}
	markRowEnded(l, r)
	if _, err := l.Remove(r.ID, ownership.Evidence{RemovedCommit: tip, Reason: reason}); err != nil {
		log.Printf("[autonomous] ownership: remove %s: %v", r.ID, err)
	}
}

// unkeepRow returns a row to ended once a pass finds nothing in the thing left to keep.
func unkeepRow(l *ownership.Ledger, r ownership.Row) {
	if r.State == ownership.StateKeep {
		markRowEnded(l, r)
	}
}

// markRowKept records the first guard that kept the thing; later passes do not rewrite it.
func markRowKept(l *ownership.Ledger, r ownership.Row, reason string) {
	if r.State == ownership.StateKeep || r.State == ownership.StateRemoved {
		return
	}
	markRowEnded(l, r)
	if _, err := l.Keep(r.ID, reason); err != nil {
		log.Printf("[autonomous] ownership: keep %s: %v", r.ID, err)
	}
}

func endAutomatonRows(prdID string) {
	l := ownership.Default()
	if l == nil {
		return
	}
	for _, r := range ownRows(l, prdID) {
		if r.State == ownership.StateAlive {
			markRowEnded(l, r)
		}
	}
}

func ownedBranchTips(ctx context.Context, repo, prdID string) map[string]string {
	tips := map[string]string{}
	l := ownership.Default()
	if l == nil {
		return tips
	}
	for _, r := range ownRows(l, prdID) {
		if r.Kind != ownership.KindBranch || r.State == ownership.StateRemoved {
			continue
		}
		if tip, exists, err := branchTip(ctx, repo, r.Name); err == nil && exists {
			tips[r.Name] = tip
		}
	}
	return tips
}

// settleOwnedRows marks removed what is no longer there, whichever step removed it.
// tips are those read before the removal; a branch still there is read now.
func settleOwnedRows(ctx context.Context, repo, prdID string, tips map[string]string) {
	l := ownership.Default()
	if l == nil || repo == "" {
		return
	}
	rows := ownRows(l, prdID)
	branchOf := map[ownership.Ref]string{}
	for _, r := range rows {
		if r.Kind == ownership.KindBranch {
			branchOf[r.Owner] = r.Name
		}
	}
	for _, r := range rows {
		if r.State == ownership.StateRemoved || r.Repository != rowPath(repo) || !rowThingGone(ctx, r.Kind, repo, r.Name) {
			continue
		}
		branch := branchOf[r.Owner]
		tip := tips[branch]
		if tip == "" && branch != "" {
			tip, _, _ = branchTip(ctx, repo, branch)
		}
		markRowRemoved(l, r, tip, "")
	}
}

// keptAsWork are the clean-up skips that say the work itself holds the entry. The
// others (a live user, retention, the pass limit) pass by themselves.
var keptAsWork = []string{cleanupSkipDirty, cleanupSkipCommits, cleanupSkipHeld, cleanupSkipNoBase}

func (m *Manager) recordCleanupRows(ctx context.Context, repo string, res WorktreeCleanupResult, tips map[string]string) {
	l := ownership.Default()
	if l == nil {
		return
	}
	key := rowPath(repo)
	for _, e := range res.Removed {
		for _, r := range l.Named(ownership.KindBranch, key, e.Branch) {
			markRowRemoved(l, r, tips[e.Branch], "")
		}
		if e.Worktree == "" {
			continue
		}
		for _, r := range l.Named(ownership.KindWorktree, key, rowPath(e.Worktree)) {
			markRowRemoved(l, r, tips[e.Branch], "")
		}
	}
	for _, e := range res.WouldRemove {
		rows := l.Named(ownership.KindBranch, key, e.Branch)
		if e.Worktree != "" {
			rows = append(rows, l.Named(ownership.KindWorktree, key, rowPath(e.Worktree))...)
		}
		for _, r := range rows {
			unkeepRow(l, r)
		}
	}
	owner := func(branch string) string {
		for _, r := range l.Named(ownership.KindBranch, key, branch) {
			if r.Owner.Level == ownership.LevelAutomaton {
				return r.Owner.ID
			}
		}
		return ""
	}
	for _, e := range res.Failed {
		if id := owner(e.Branch); id != "" {
			settleOwnedRows(ctx, repo, id, tips)
		}
	}
	for _, s := range res.Skipped {
		id := owner(s.Branch)
		if id == "" {
			continue
		}
		settleOwnedRows(ctx, repo, id, tips)
		// The report holds a running Automaton's branch too; that is not kept work.
		prd, ok := m.store.GetPRD(id)
		if !ok || !slices.Contains(keptAsWork, s.Reason) {
			continue
		}
		var status PRDStatus
		m.readLocked(func() { status = prd.Status })
		if !m.cleanupFinishedStatus(status) {
			continue
		}
		mine := slices.DeleteFunc(ownRows(l, id), func(r ownership.Row) bool { return r.Owner.Level != ownership.LevelAutomaton })
		newlyKept := slices.ContainsFunc(mine, func(r ownership.Row) bool {
			return r.State != ownership.StateKeep && r.State != ownership.StateRemoved
		})
		for _, r := range mine {
			markRowKept(l, r, s.Reason+": "+s.Detail)
		}
		if newlyKept && status == PRDCancelled {
			m.raiseCancelledWorkQuestion(ctx, prd, repo, s)
		}
	}
}

var taskKeptAsWork = []string{taskKeepUncommitted, taskKeepUnmerged, taskKeepDetached, taskKeepUnverified, taskKeepNoDefaultBranch}

func recordTaskCleanupRows(ctx context.Context, repo, prdID string, kept []TaskWorktreeKept, tips map[string]string, landed func(tip string) bool) {
	l := ownership.Default()
	if l == nil || repo == "" {
		return
	}
	settleOwnedRows(ctx, repo, prdID, tips)
	for _, k := range kept {
		removable := k.Reason == taskKeepReportMode || k.Reason == taskKeepOverLimit
		if !removable && !slices.Contains(taskKeptAsWork, k.Reason) {
			continue
		}
		for _, r := range ownRows(l, prdID) {
			if r.Owner != (ownership.Ref{Level: ownership.LevelTask, ID: k.TaskID}) {
				continue
			}
			if removable {
				// A result that names a work tree was returned before the branch was looked at.
				if r.Kind == ownership.KindWorktree || k.Worktree == "" || landed(k.BranchTip) {
					unkeepRow(l, r)
				}
			} else {
				markRowKept(l, r, k.Reason+": "+k.Detail)
			}
		}
	}
}

func (m *Manager) raiseCancelledWorkQuestion(ctx context.Context, prd *PRD, repo string, s WorktreeCleanupSkipped) {
	store, enabled := m.operatorQuestionChannel()
	if !enabled {
		return
	}
	f := FinishedWorkFinding{Automaton: prd.ID, Title: prd.Title, Status: string(PRDCancelled), Cause: FinishedWorkNotMerged, Branch: s.Branch}
	q := buildFinishedWorkQuestion(prd, f, fwCandidate{id: prd.ID, cause: f.Cause})
	q.Text = fmt.Sprintf("Nothing is removed yet. Automaton %s (%s) was cancelled and its branch %s holds work that is not on the default branch: %s. What should happen to it?",
		prd.ID, prd.Title, s.Branch, keptWorkContents(ctx, repo, prd, s))
	if _, _, err := store.RaiseUnlessOpenSourceLine(q); err != nil {
		log.Printf("[autonomous] prd=%s cancelled work question: %v", prd.ID, err)
	}
}

func keptWorkContents(ctx context.Context, repo string, prd *PRD, s WorktreeCleanupSkipped) string {
	var parts []string
	if base := prd.Git.BaseBranch; base != "" {
		if cmp := CompareBranchToMain(ctx, NewMergeGitRunner(), repo, s.Branch, base); cmp.Ahead > 0 {
			parts = append(parts, fmt.Sprintf("%d commit(s) are not on %s", cmp.Ahead, base))
		}
	}
	files := s.Files
	if len(files) == 0 && s.Worktree != "" {
		if out, err := NewMergeGitRunner().Run(ctx, s.Worktree, "status", "--porcelain"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				if len(line) > 3 {
					files = append(files, strings.TrimSpace(line[3:]))
				}
			}
		}
	}
	if n := len(files); n > 0 {
		shown := files[:min(n, 5)]
		list := strings.Join(shown, ", ")
		if n > len(shown) {
			list += fmt.Sprintf(" and %d more", n-len(shown))
		}
		parts = append(parts, "files not committed, or in an ignored folder: "+list)
	}
	if s.Detail != "" {
		parts = append(parts, s.Detail)
	}
	if len(parts) == 0 {
		parts = append(parts, s.Reason)
	}
	return strings.Join(parts, "; ")
}

func keptWork(ctx context.Context, prdID string) string {
	l := ownership.Default()
	if l == nil {
		return ""
	}
	var kept []string
	for _, r := range ownRows(l, prdID) {
		if r.State == ownership.StateKeep && !rowThingGone(ctx, r.Kind, r.Repository, r.Name) {
			kept = append(kept, fmt.Sprintf("%s %s (%s)", r.Kind, r.Name, r.Evidence.Reason))
		}
	}
	return strings.Join(kept, "; ")
}

func keptOrUnlandedWork(ctx context.Context, prd *PRD) string {
	if kept := keptWork(ctx, prd.ID); kept != "" {
		return kept
	}
	return unlandedWork(ctx, prd)
}

func unlandedWork(ctx context.Context, prd *PRD) string {
	l := ownership.Default()
	base := prd.Git.BaseBranch
	if l == nil || base == "" || prd.Status != PRDCancelled {
		return ""
	}
	git := NewMergeGitRunner()
	for _, r := range ownRows(l, prd.ID) {
		if r.Kind != ownership.KindBranch || r.Owner.Level != ownership.LevelAutomaton {
			continue
		}
		cmp := CompareBranchToMain(ctx, git, r.Repository, r.Name, base)
		if cmp.State == MergeStateMerged || cmp.State == MergeStateEmpty || cmp.State == MergeStateUnknown && rowThingGone(ctx, r.Kind, r.Repository, r.Name) {
			continue
		}
		return fmt.Sprintf("%s %s (%s)", r.Kind, r.Name, cleanupSkipCommits)
	}
	return ""
}
