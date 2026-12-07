package autonomous

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// MergeQueueState is where one landing queue entry stands.
type MergeQueueState string

// States of a landing queue entry; the last three close it.
const (
	MergeQueueWaiting    MergeQueueState = "waiting"
	MergeQueueRefreshing MergeQueueState = "refreshing"
	MergeQueueChecking   MergeQueueState = "checking"
	MergeQueueLanding    MergeQueueState = "landing"
	MergeQueueLanded     MergeQueueState = "landed"
	MergeQueueSentBack   MergeQueueState = "sent_back"
	MergeQueueWithdrawn  MergeQueueState = "withdrawn"
)

// Landing kinds of an entry; empty means the project has no approved profile.
const (
	LandingKindDirect          = "direct"
	LandingKindPullRequest     = "pull_request"
	LandingKindForkPullRequest = "fork_pull_request"
	LandingKindNone            = "none"
)

const auditMergeQueueMove = "merge_queue_move"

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
}

// MergeQueueMove is one change of an entry's state. An empty RunID or
// MergeCommit keeps what the entry holds; Reason always replaces.
type MergeQueueMove struct {
	State       MergeQueueState
	Reason      string
	RunID       string
	MergeCommit string
}

func (s MergeQueueState) open() bool {
	switch s {
	case MergeQueueWaiting, MergeQueueRefreshing, MergeQueueChecking, MergeQueueLanding:
		return true
	}
	return false
}

func (s MergeQueueState) known() bool {
	return s.open() || s == MergeQueueLanded || s == MergeQueueSentBack || s == MergeQueueWithdrawn
}

// One lock for all handles: every call rereads the file, so two handles on a
// project cannot lose each other's writes.
var mergeQueueMu sync.Mutex

// MergeQueue is the persistent landing queue of one project.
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
		e.State, e.Reason, e.StateAt = mv.State, mv.Reason, time.Now().UTC()
		if mv.RunID != "" {
			e.RunID = mv.RunID
		}
		if mv.MergeCommit != "" {
			e.MergeCommit = mv.MergeCommit
		}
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
	q.audit(auditMergeQueueMove, map[string]any{
		"project": e.Project, "entry_id": e.ID, "automaton_id": e.AutomatonID, "tip": e.Tip,
		"from": string(from), "to": string(e.State), "reason": e.Reason,
	})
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
