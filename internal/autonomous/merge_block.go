// Merge block bookkeeping: the record on Task.MergeBlock that says why a
// verified task's branch has not been folded into the Automaton branch.
package autonomous

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
)

// Merge block kinds (MergeBlock.Kind).
const (
	// MergeBlockKindDirtyWorktree: the Automaton worktree has uncommitted
	// tracked changes, so MergeTaskBranch refuses to merge.
	MergeBlockKindDirtyWorktree = "dirty_worktree"
	// Reason carries the error text.
	MergeBlockKindMergeFailed = "merge_failed"
)

// setMergeBlock records b on the task and saves it. When the task already
// carries a block of the same Kind, the original Since is kept and Attempts is
// incremented; otherwise the block starts fresh (Since defaults to now,
// Attempts to 1).
func (m *Manager) setMergeBlock(t *Task, b MergeBlock) error {
	m.store.WithLock(func() {
		if prev := t.MergeBlock; prev != nil && prev.Kind == b.Kind {
			if !prev.Since.IsZero() {
				b.Since = prev.Since
			}
			b.Attempts = prev.Attempts + 1
		} else {
			if b.Since.IsZero() {
				b.Since = time.Now()
			}
			if b.Attempts < 1 {
				b.Attempts = 1
			}
		}
		t.MergeBlock = &b
	})
	if err := m.store.SaveTask(t); err != nil {
		return err
	}
	m.refreshMergeBlockTriageFor(t)
	return nil
}

// clearMergeBlock removes the task's merge block record, saving only when
// there was one.
func (m *Manager) clearMergeBlock(t *Task) error {
	return m.clearMergeBlockOfKind(t, "")
}

func (m *Manager) clearMergeBlockOfKind(t *Task, kind string) error {
	had := false
	m.store.WithLock(func() {
		if t.MergeBlock != nil && (kind == "" || t.MergeBlock.Kind == kind) {
			had = true
			t.MergeBlock = nil
		}
	})
	if !had {
		return nil
	}
	if err := m.store.SaveTask(t); err != nil {
		return err
	}
	m.refreshMergeBlockTriageFor(t)
	return nil
}

// recordMergeFailure saves a MergeTaskBranch error as a merge block; the alert
// fires once per reason, and a block saved since started is left alone.
func (m *Manager) recordMergeFailure(t *Task, merr error, started time.Time) {
	reason := strings.TrimPrefix(merr.Error(), "task merge: ")
	var first, saved bool
	m.store.WithLock(func() {
		prev := t.MergeBlock
		saved = prev != nil && !prev.LastRetryAt.Before(started)
		first = prev == nil || prev.Kind != MergeBlockKindMergeFailed || prev.Reason != reason
	})
	if saved {
		return
	}
	blk := MergeBlock{
		Kind:        MergeBlockKindMergeFailed,
		Reason:      reason,
		Action:      "Fix the cause named above; the merge is retried automatically",
		LastRetryAt: time.Now(),
	}
	if err := m.setMergeBlock(t, blk); err != nil {
		log.Printf("[autonomous] %s/%s merge failure block: %v", t.PRDID, t.ID, err)
		return
	}
	if first {
		m.alertMergeBlocked(t, &blk)
	}
}

// refreshMergeBlockTriageFor refreshes the triage record of the task's
// Automaton; a task whose Automaton is not in the store changes nothing.
func (m *Manager) refreshMergeBlockTriageFor(t *Task) {
	if prd, ok := m.store.GetPRD(t.PRDID); ok {
		m.refreshMergeBlockTriage(prd)
	}
}

// refreshMergeBlockTriage writes or refreshes the Automaton's triage record
// while at least one task is merge blocked, even though the Automaton keeps
// running, and removes the merge-blocked part when none is. A failed or
// blocked record keeps its own fields: only its MergeBlocks list changes.
func (m *Manager) refreshMergeBlockTriage(prd *PRD) {
	if m == nil || m.store == nil || prd == nil {
		return
	}
	now := time.Now()
	for attempt := 0; attempt < 3; attempt++ {
		view, ok := m.store.SnapshotPRD(prd.ID)
		if !ok {
			return
		}
		// A new record's retry numbers are resolved from the copy, before the
		// commit takes the store lock: resolving them reads retry profiles from
		// the store and takes the manager lock, which Status holds while it
		// takes the store lock.
		var budget TriageRetryBudget
		resolved := len(mergeBlocksOf(view)) > 0
		if resolved {
			budget = m.ResolvedTriageBudget(view)
		}
		err := m.store.CommitPRDIfRev(prd.ID, view.Rev, func(p *PRD) bool {
			blocks := mergeBlocksOf(p) // the tasks as they are at commit time
			switch tr := p.Triage; {
			case tr == nil && len(blocks) == 0:
				return false
			case tr == nil && !resolved:
				return false // a block appeared: resolve the budget first
			case tr == nil:
				name, member := m.mergeBlockOwner(p)
				p.Triage = &TriageRecord{
					AutomationID: p.AutomationID, AutomationName: name, MemberID: member,
					PRDID: p.ID, PRDTitle: p.Title, Status: TriageStatusMergeBlocked,
					RetryBudget: budget, FirstSeenAt: now, UpdatedAt: now,
					MergeBlocks: blocks,
				}
			case tr.Status == TriageStatusMergeBlocked && len(blocks) == 0:
				p.Triage = nil
			case tr.Status == TriageStatusMergeBlocked ||
				tr.Status == string(PRDFailed) || tr.Status == string(PRDBlocked):
				if len(tr.MergeBlocks) == 0 && len(blocks) == 0 {
					return false
				}
				tr.MergeBlocks = blocks
				tr.UpdatedAt = now
			default:
				return false // merge_pending and other records are left alone
			}
			return true
		})
		if err == nil || !errors.Is(err, ErrPRDStale) {
			if err != nil {
				log.Printf("[autonomous] merge block triage for %s: %v", prd.ID, err)
			}
			return
		}
	}
}

// mergeBlockOwner resolves the owning Automation's name and member ID.
func (m *Manager) mergeBlockOwner(p *PRD) (name, member string) {
	if m.automations == nil || p.AutomationID == "" {
		return "", ""
	}
	a, ok := m.automations.Get(p.AutomationID)
	if !ok {
		return "", ""
	}
	for i := range a.Members {
		if a.Members[i].PRDID == p.ID {
			return a.Name, a.Members[i].ID
		}
	}
	return a.Name, ""
}

// dirtyWorktreeFileCap is the most file names a dirty-worktree block lists.
const dirtyWorktreeFileCap = 20

// dirtyWorktreeBlock reports the uncommitted tracked edits in the worktree at
// dir as a MergeBlock, or nil when the tree is clean. It only reads; the
// edits are never discarded, stashed or committed.
func dirtyWorktreeBlock(ctx context.Context, dir string) *MergeBlock {
	return dirtyWorktreeBlockWith(ctx, dir, defaultDriftGitRunner)
}

// dirtyWorktreeBlockWith is dirtyWorktreeBlock with an explicit git runner.
// Tracked files whose only change is the daemon's own marked sections are not
// real edits and are left out of the listing.
func dirtyWorktreeBlockWith(ctx context.Context, dir string, run driftGitRunner) *MergeBlock {
	out := dropDaemonOnlyStatusEntries(ctx, dir, gitText(ctx, dir, "status", "--porcelain", "--untracked-files=no"), run)
	var files []string
	total := 0
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if len(line) < 4 {
			continue
		}
		name := strings.TrimSpace(line[3:])
		if i := strings.LastIndex(name, " -> "); i >= 0 {
			name = name[i+4:]
		}
		total++
		if len(files) < dirtyWorktreeFileCap {
			files = append(files, name)
		}
	}
	if total == 0 {
		return nil
	}
	list := strings.Join(files, ", ")
	if total > len(files) {
		list += fmt.Sprintf(" and %d more", total-len(files))
	}
	return &MergeBlock{
		Kind:   MergeBlockKindDirtyWorktree,
		Reason: dirtyWorktreeReason(dir, list),
		Action: "Commit or discard those edits in the worktree, then the merge is retried automatically",
		Files:  files,
	}
}

const (
	dirtyWorktreeReasonLead = "The Automaton worktree "
	dirtyWorktreeReasonMid  = " has uncommitted edits to "
	dirtyWorktreeReasonTail = ", so finished task branches cannot be merged into it"
)

func dirtyWorktreeReason(dir, list string) string {
	return dirtyWorktreeReasonLead + dir + dirtyWorktreeReasonMid + list + dirtyWorktreeReasonTail
}

func dirtyWorktreeReasonParts(reason string) (dir, list string, ok bool) {
	rest, ok := strings.CutPrefix(reason, dirtyWorktreeReasonLead)
	if !ok {
		return "", "", false
	}
	rest, ok = strings.CutSuffix(rest, dirtyWorktreeReasonTail)
	if !ok {
		return "", "", false
	}
	return strings.Cut(rest, dirtyWorktreeReasonMid)
}

// alertMergeBlocked raises the one operator alert for a newly blocked task.
func (m *Manager) alertMergeBlocked(t *Task, b *MergeBlock) {
	if m == nil || b == nil {
		return
	}
	if fn := m.AlertSink(); fn != nil {
		fn(mergeBlockedNotice(t.Title, b))
	}
}

func mergeBlockedNotice(task string, b *MergeBlock) alerts.Notice {
	if b.Kind == MergeBlockKindDirtyWorktree {
		if dir, list, ok := dirtyWorktreeReasonParts(b.Reason); ok {
			return alerts.CodeAutomatonMergeBlockedDirtyWorktree.Notice(alerts.LevelWarn, task, dir, list)
		}
	}
	return alerts.CodeAutomatonMergeBlockedFailed.Notice(alerts.LevelWarn, task, b.Reason)
}

func mergeBlocksOf(snap *PRD) []TriageMergeBlock {
	var blocks []TriageMergeBlock
	for i := range snap.Story {
		for j := range snap.Story[i].Tasks {
			t := &snap.Story[i].Tasks[j]
			if t.MergeBlock == nil {
				continue
			}
			blocks = append(blocks, TriageMergeBlock{
				TaskID: t.ID, TaskTitle: t.Title, Reason: t.MergeBlock.Reason,
				Action: t.MergeBlock.Action, Since: t.MergeBlock.Since, Attempts: t.MergeBlock.Attempts,
			})
		}
	}
	return blocks
}
