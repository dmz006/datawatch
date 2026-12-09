package autonomous

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/audit"
)

type MergeQueueState string

// States of a landing queue entry; the last three close it. The middle five belong
// to the pull-request kind, which has no landing state of its own.
const (
	MergeQueueWaiting            MergeQueueState = "waiting"
	MergeQueueRefreshing         MergeQueueState = "refreshing"
	MergeQueueChecking           MergeQueueState = "checking"
	MergeQueueLanding            MergeQueueState = "landing"
	MergeQueueToOpen             MergeQueueState = "to_open"
	MergeQueueChecksPending      MergeQueueState = "checks_pending"
	MergeQueueReviewPending      MergeQueueState = "review_pending"
	MergeQueueMerged             MergeQueueState = "merged"
	MergeQueueClosedWithoutMerge MergeQueueState = "closed_without_merge"
	MergeQueueLanded             MergeQueueState = "landed"
	MergeQueueSentBack           MergeQueueState = "sent_back"
	MergeQueueWithdrawn          MergeQueueState = "withdrawn"
)

// Landing kinds of an entry; empty means the project has no approved profile.
const (
	LandingKindDirect          = "direct"
	LandingKindPullRequest     = "pull_request"
	LandingKindForkPullRequest = "fork_pull_request"
	LandingKindNone            = "none"
)

const auditMergeQueueMove = audit.ActionMergeQueueMove

// MergeQueuePullRequest is what a pull-request entry knows of its pull request. Checks,
// Review, HostState and MergeMethod hold the words of the repository host interface.
type MergeQueuePullRequest struct {
	Host          string    `json:"host,omitempty"`
	PRID          string    `json:"pr_id,omitempty"`
	PRURL         string    `json:"pr_url,omitempty"`
	PushedBranch  string    `json:"pushed_branch,omitempty"`
	RefreshedTip  string    `json:"refreshed_tip,omitempty"`
	PushedTip     string    `json:"pushed_tip,omitempty"`
	Checks        string    `json:"checks,omitempty"`
	Review        string    `json:"review,omitempty"`
	HostState     string    `json:"host_state,omitempty"`
	MergeMethod   string    `json:"merge_method,omitempty"`
	OpenedAt      time.Time `json:"opened_at,omitzero"`
	LastReadAt    time.Time `json:"last_read_at,omitzero"`
	ApprovedWords string    `json:"approved_words,omitempty"`
}

// merge replaces each field the update sets and keeps the rest.
func (p *MergeQueuePullRequest) merge(u MergeQueuePullRequest) {
	for dst, src := range map[*string]string{
		&p.Host: u.Host, &p.PRID: u.PRID, &p.PRURL: u.PRURL, &p.PushedBranch: u.PushedBranch,
		&p.RefreshedTip: u.RefreshedTip, &p.PushedTip: u.PushedTip, &p.Checks: u.Checks, &p.Review: u.Review,
		&p.HostState: u.HostState, &p.MergeMethod: u.MergeMethod, &p.ApprovedWords: u.ApprovedWords,
	} {
		if src != "" {
			*dst = src
		}
	}
	if !u.OpenedAt.IsZero() {
		p.OpenedAt = u.OpenedAt
	}
	if !u.LastReadAt.IsZero() {
		p.LastReadAt = u.LastReadAt
	}
}

// MergeQueueEntry is one Automaton at one branch tip, waiting to land or closed.
type MergeQueueEntry struct {
	ID           string          `json:"id"`
	Project      string          `json:"project"`
	AutomatonID  string          `json:"automaton_id"`
	AutomationID string          `json:"automation_id,omitempty"`
	Branch       string          `json:"branch"`
	Tip          string          `json:"tip"`
	Basis        string          `json:"basis"`
	PlanRef      string          `json:"plan_ref,omitempty"`
	PlanPosition int             `json:"plan_position"`
	LandingKind  string          `json:"landing_kind"`
	TargetBranch string          `json:"target_branch"`
	State        MergeQueueState `json:"state"`
	Reason       string          `json:"reason,omitempty"`
	RunID        string          `json:"run_id,omitempty"`
	MergeCommit  string          `json:"merge_commit,omitempty"`
	GroupID      string          `json:"group_id,omitempty"`
	Attempts     int             `json:"attempts"`
	EnteredAt    time.Time       `json:"entered_at"`
	StateAt      time.Time       `json:"state_at"`
	MergeQueuePullRequest
}

// MergeQueueMove is one change of an entry's state. An empty RunID, MergeCommit
// or pull-request field keeps what the entry holds; Reason always replaces.
type MergeQueueMove struct {
	State       MergeQueueState
	Reason      string
	RunID       string
	MergeCommit string
	PullRequest MergeQueuePullRequest
}

func (s MergeQueueState) open() bool {
	switch s {
	case MergeQueueWaiting, MergeQueueRefreshing, MergeQueueChecking, MergeQueueLanding,
		MergeQueueToOpen, MergeQueueChecksPending, MergeQueueReviewPending, MergeQueueMerged, MergeQueueClosedWithoutMerge:
		return true
	}
	return false
}

func (s MergeQueueState) known() bool {
	return s.open() || s == MergeQueueLanded || s == MergeQueueSentBack || s == MergeQueueWithdrawn
}

func (s MergeQueueState) pullRequestOnly() bool {
	switch s {
	case MergeQueueToOpen, MergeQueueChecksPending, MergeQueueReviewPending, MergeQueueMerged, MergeQueueClosedWithoutMerge:
		return true
	}
	return false
}

// pullRequestPath is every move a pull-request entry may make. A read that changes
// no state is the move from a pending state to itself.
var pullRequestPath = map[MergeQueueState][]MergeQueueState{
	MergeQueueWaiting:    {MergeQueueRefreshing, MergeQueueWithdrawn},
	MergeQueueRefreshing: {MergeQueueChecking, MergeQueueWaiting, MergeQueueSentBack, MergeQueueWithdrawn},
	MergeQueueChecking: {MergeQueueToOpen, MergeQueueChecksPending, MergeQueueReviewPending, MergeQueueWaiting,
		MergeQueueSentBack, MergeQueueWithdrawn},
	MergeQueueToOpen: {MergeQueueToOpen, MergeQueueChecksPending, MergeQueueReviewPending, MergeQueueWaiting,
		MergeQueueSentBack, MergeQueueWithdrawn},
	MergeQueueChecksPending: {MergeQueueChecksPending, MergeQueueReviewPending, MergeQueueMerged, MergeQueueClosedWithoutMerge,
		MergeQueueRefreshing, MergeQueueSentBack, MergeQueueWithdrawn},
	MergeQueueReviewPending: {MergeQueueReviewPending, MergeQueueChecksPending, MergeQueueMerged, MergeQueueClosedWithoutMerge,
		MergeQueueRefreshing, MergeQueueSentBack, MergeQueueWithdrawn},
	MergeQueueMerged:             {MergeQueueLanded},
	MergeQueueClosedWithoutMerge: {MergeQueueSentBack, MergeQueueLanded, MergeQueueWithdrawn},
}

// checkPullRequestMove refuses a move the entry's kind does not allow. The path binds
// the pull-request kind; the other kinds move as before but never into its states.
func checkPullRequestMove(e MergeQueueEntry, next MergeQueueEntry) error {
	from, to := e.State, next.State
	if e.LandingKind != LandingKindPullRequest {
		if to.pullRequestOnly() || from.pullRequestOnly() {
			return fmt.Errorf("merge queue: %s is a state of the pull-request kind, and entry %s is %q", to, e.ID, e.LandingKind)
		}
		return nil
	}
	if !slices.Contains(pullRequestPath[from], to) {
		return fmt.Errorf("merge queue: a pull-request entry cannot move from %s to %s", from, to)
	}
	switch to {
	case MergeQueueChecksPending, MergeQueueReviewPending:
		if next.PRID == "" || next.PushedTip == "" {
			return fmt.Errorf("merge queue: entry %s waits on a pull request that is not recorded: no pr_id or pushed_tip", e.ID)
		}
		if next.ApprovedWords == "" {
			return fmt.Errorf("merge queue: entry %s has no approved_words, so nothing may be opened on the host", e.ID)
		}
	case MergeQueueMerged:
		if next.PRID == "" || next.MergeCommit == "" {
			return fmt.Errorf("merge queue: entry %s is merged without a pull request or a merge commit", e.ID)
		}
	case MergeQueueClosedWithoutMerge:
		if next.PRID == "" {
			return fmt.Errorf("merge queue: entry %s is closed without a recorded pull request", e.ID)
		}
	}
	return nil
}

// One lock for all handles: every call rereads the file, so two handles on a
// project cannot lose each other's writes.
var mergeQueueMu sync.Mutex

type MergeQueue struct {
	project string
	path    string
	audit   func(action string, details map[string]any)
}

// NewMergeQueue opens project's queue under dir. A missing file is an empty
// queue; an unreadable or corrupt file is an error and is never empty.
func NewMergeQueue(dir, project string, audit func(string, map[string]any)) (*MergeQueue, error) {
	if project == "" || strings.ContainsAny(project, `/\`) {
		return nil, fmt.Errorf("merge queue: project name %q is empty or holds a path separator", project)
	}
	q := &MergeQueue{project: project, path: filepath.Join(dir, "merge-queue-"+project+".json"), audit: audit}
	if _, err := q.List(); err != nil {
		return nil, err
	}
	return q, nil
}

// List returns every entry, open and closed, in the order they were made.
func (q *MergeQueue) List() ([]MergeQueueEntry, error) {
	mergeQueueMu.Lock()
	defer mergeQueueMu.Unlock()
	return q.readLocked()
}

// Add records a waiting entry. When the Automaton already has an open entry at
// that tip it returns that one and false.
func (q *MergeQueue) Add(e MergeQueueEntry) (MergeQueueEntry, bool, error) {
	if e.AutomatonID == "" || e.Tip == "" {
		return MergeQueueEntry{}, false, errors.New("merge queue: an entry needs an Automaton and a branch tip")
	}
	switch e.LandingKind {
	case "", LandingKindDirect, LandingKindPullRequest, LandingKindForkPullRequest, LandingKindNone:
	default:
		return MergeQueueEntry{}, false, fmt.Errorf("merge queue: unknown landing kind %q", e.LandingKind)
	}
	out, added, err := q.add(e)
	if added {
		q.record(out, "")
	}
	return out, added, err
}

func (q *MergeQueue) add(e MergeQueueEntry) (MergeQueueEntry, bool, error) {
	mergeQueueMu.Lock()
	defer mergeQueueMu.Unlock()
	entries, err := q.readLocked()
	if err != nil {
		return MergeQueueEntry{}, false, err
	}
	attempts := 0
	for _, cur := range entries {
		if cur.AutomatonID != e.AutomatonID {
			continue
		}
		if cur.Tip == e.Tip && cur.State.open() {
			return cur, false, nil
		}
		attempts = max(attempts, cur.Attempts)
	}
	now := time.Now().UTC()
	e.ID, e.Project, e.State = newID(), q.project, MergeQueueWaiting
	e.Attempts, e.EnteredAt, e.StateAt = attempts+1, now, now
	if err := q.writeLocked(append(entries, e)); err != nil {
		return MergeQueueEntry{}, false, err
	}
	return e, true, nil
}

// Move changes an open entry. A closed entry never changes again: finished work
// comes back as a new entry.
func (q *MergeQueue) Move(id string, mv MergeQueueMove) (MergeQueueEntry, error) {
	if !mv.State.known() {
		return MergeQueueEntry{}, fmt.Errorf("merge queue: unknown state %q", mv.State)
	}
	out, from, err := q.move(id, mv)
	if err != nil {
		return MergeQueueEntry{}, err
	}
	q.record(out, from)
	return out, nil
}

func (q *MergeQueue) move(id string, mv MergeQueueMove) (MergeQueueEntry, MergeQueueState, error) {
	mergeQueueMu.Lock()
	defer mergeQueueMu.Unlock()
	entries, err := q.readLocked()
	if err != nil {
		return MergeQueueEntry{}, "", err
	}
	for i := range entries {
		e := &entries[i]
		if e.ID != id {
			continue
		}
		from := e.State
		if !from.open() {
			return MergeQueueEntry{}, "", fmt.Errorf("merge queue: entry %s is closed (%s)", id, from)
		}
		next := *e
		next.State, next.Reason, next.StateAt = mv.State, mv.Reason, time.Now().UTC()
		if mv.RunID != "" {
			next.RunID = mv.RunID
		}
		if mv.MergeCommit != "" {
			next.MergeCommit = mv.MergeCommit
		}
		next.MergeQueuePullRequest.merge(mv.PullRequest)
		if err := checkPullRequestMove(*e, next); err != nil {
			return MergeQueueEntry{}, "", err
		}
		*e = next
		if err := q.writeLocked(entries); err != nil {
			return MergeQueueEntry{}, "", err
		}
		return *e, from, nil
	}
	return MergeQueueEntry{}, "", fmt.Errorf("merge queue: no entry %s in project %s", id, q.project)
}

func (q *MergeQueue) record(e MergeQueueEntry, from MergeQueueState) {
	if q.audit == nil {
		return
	}
	details := map[string]any{
		"project": e.Project, "entry_id": e.ID, "automaton_id": e.AutomatonID, "tip": e.Tip,
		"from": string(from), "to": string(e.State), "reason": e.Reason,
	}
	if e.PRID != "" {
		details["pr_id"] = e.PRID
	}
	q.audit(auditMergeQueueMove, details)
}

func (q *MergeQueue) readLocked() ([]MergeQueueEntry, error) {
	data, err := os.ReadFile(q.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []MergeQueueEntry{}, nil
		}
		return nil, fmt.Errorf("read merge queue: %w", err)
	}
	var entries []MergeQueueEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("parse merge queue %s: %w", q.path, err)
	}
	if entries == nil {
		return nil, fmt.Errorf("parse merge queue %s: file holds null", q.path)
	}
	return entries, nil
}

func (q *MergeQueue) writeLocked(entries []MergeQueueEntry) error {
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	if err := replaceFile(q.path, data, 0o600); err != nil {
		return fmt.Errorf("write merge queue: %w", err)
	}
	return nil
}
