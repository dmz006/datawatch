// Package ownership is the record of what datawatch creates, who owns it and when it ends.
// It imports only the file sealing package, so that low packages can register into it.
package ownership

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/dmz006/datawatch/internal/secfile"
)

// Kind is what a row records.
type Kind string

// The kinds.
const (
	KindWorktree        Kind = "worktree"
	KindBranch          Kind = "branch"
	KindPushedBranch    Kind = "pushed_branch"
	KindCheckpoint      Kind = "checkpoint"
	KindRef             Kind = "ref"
	KindFolder          Kind = "folder"
	KindCache           Kind = "cache"
	KindProcess         Kind = "process"
	KindMCPRegistration Kind = "mcp_registration"
)

var kinds = []Kind{KindWorktree, KindBranch, KindPushedBranch, KindCheckpoint, KindRef,
	KindFolder, KindCache, KindProcess, KindMCPRegistration}

// Level is the kind of object that owns a row.
type Level string

// The levels. Not a closed list: some creators are owned by something else, such as a merge run.
const (
	LevelProduct    Level = "product"
	LevelProject    Level = "project"
	LevelAutomation Level = "automation"
	LevelAutomaton  Level = "automaton"
	LevelTask       Level = "task"
	LevelSession    Level = "session"
)

// Ref names an owner or an object above it.
type Ref struct {
	Level Level  `json:"level"`
	ID    string `json:"id"`
}

// EndRule says what ends the thing a row records.
type EndRule string

// The end rules.
const (
	EndsWithOwner      EndRule = "owner_end"
	EndsDaysAfterOwner EndRule = "days_after_owner_end"
	EndsWithAutomation EndRule = "automation_completed_or_dropped"
	EndsOnRelease      EndRule = "operator_releases"
)

// EndsWhen is a row's end rule. Days is used by EndsDaysAfterOwner only.
type EndsWhen struct {
	Rule EndRule `json:"rule"`
	Days int     `json:"days,omitempty"`
}

// State is where a row is in its life.
type State string

// The states.
const (
	StateAlive   State = "alive"
	StateEnded   State = "ended"
	StateRemoved State = "removed"
	StateKeep    State = "work_to_keep"
)

// Creator is the code place and the actor that made the thing.
type Creator struct {
	Place string `json:"place,omitempty"`
	Actor string `json:"actor,omitempty"`
}

// Evidence is what lets a removal be checked or undone.
type Evidence struct {
	Commit        string `json:"commit,omitempty"`
	RemovedCommit string `json:"removed_commit,omitempty"`
	Bytes         int64  `json:"bytes,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

// Pin says who asked for a thing to be kept, and when.
type Pin struct {
	By string    `json:"by"`
	At time.Time `json:"at"`
}

// Row is one created thing.
type Row struct {
	ID         string     `json:"id"`
	UID        string     `json:"uid"`
	Kind       Kind       `json:"kind"`
	Name       string     `json:"name"`
	Machine    string     `json:"machine"`
	Repository string     `json:"repository,omitempty"`
	Owner      Ref        `json:"owner"`
	Parents    []Ref      `json:"parents,omitempty"`
	EndsWhen   EndsWhen   `json:"ends_when"`
	CreatedBy  Creator    `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	State      State      `json:"state"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
	RemovedAt  *time.Time `json:"removed_at,omitempty"`
	Evidence   Evidence   `json:"evidence"`
	Pin        *Pin       `json:"pin,omitempty"`
}

func (r Row) clone() Row {
	r.Parents = slices.Clone(r.Parents)
	if r.EndedAt != nil {
		t := *r.EndedAt
		r.EndedAt = &t
	}
	if r.RemovedAt != nil {
		t := *r.RemovedAt
		r.RemovedAt = &t
	}
	if r.Pin != nil {
		p := *r.Pin
		r.Pin = &p
	}
	return r
}

func (r Row) check() error {
	switch {
	case !slices.Contains(kinds, r.Kind):
		return fmt.Errorf("ownership: unknown kind %q", r.Kind)
	case r.Name == "":
		return errors.New("ownership: a row needs a name")
	case r.Owner.Level == "" || r.Owner.ID == "":
		return errors.New("ownership: a row needs an owner level and id")
	}
	switch r.EndsWhen.Rule {
	case EndsWithOwner, EndsWithAutomation, EndsOnRelease:
		return nil
	case EndsDaysAfterOwner:
		if r.EndsWhen.Days > 0 {
			return nil
		}
		return errors.New("ownership: the days rule needs a number of days")
	}
	return fmt.Errorf("ownership: unknown end rule %q", r.EndsWhen.Rule)
}

// Audit action names, one event per successful write.
const (
	AuditCreated = "ownership_row_created"
	AuditUpdated = "ownership_row_updated"
)

// AuditFunc receives one audit event per successful write.
type AuditFunc func(action, subject string, details map[string]any)

// Options are the ledger's settings.
type Options struct {
	// Machine fills a row that names none.
	Machine string
	Audit   AuditFunc
}

var (
	// ErrNotFound means no row has that id or uid.
	ErrNotFound = errors.New("ownership: no row matches that reference")
	// ErrMove means the row's state does not allow the change.
	ErrMove = errors.New("ownership: a row cannot move that way")
)

// Ledger holds one file per row under its folder and an index in memory.
// Every method on a nil Ledger does nothing.
type Ledger struct {
	root string
	key  []byte
	opts Options

	mu    sync.RWMutex
	byUID map[string]*Row
	byID  map[string]string
}

var defaultLedger atomic.Pointer[Ledger]

// SetDefault sets the ledger that creators register into.
func SetDefault(l *Ledger) { defaultLedger.Store(l) }

// Default is the ledger set by SetDefault, or nil.
func Default() *Ledger { return defaultLedger.Load() }

type envelope struct {
	Version int      `json:"v"`
	Meta    metadata `json:"meta"`
	Sealed  string   `json:"sealed"`
}

// metadata is all that a sealed file keeps readable: no name, owner or repository.
type metadata struct {
	Kind      Kind       `json:"kind"`
	State     State      `json:"state"`
	ID        string     `json:"id"`
	UID       string     `json:"uid"`
	CreatedAt time.Time  `json:"created_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	RemovedAt *time.Time `json:"removed_at,omitempty"`
}

// Open opens (creating if needed) the ledger under dir/ownership. A nil key stores plain files.
// A row file that cannot be read is logged and skipped; it never fails the open.
func Open(dir string, key []byte, opts Options) (*Ledger, error) {
	if key != nil && len(key) != 32 {
		return nil, fmt.Errorf("ownership: key must be 32 bytes, got %d", len(key))
	}
	l := &Ledger{
		root:  filepath.Join(dir, "ownership"),
		key:   slices.Clone(key),
		opts:  opts,
		byUID: map[string]*Row{},
		byID:  map[string]string{},
	}
	if err := os.MkdirAll(l.root, 0o700); err != nil {
		return nil, fmt.Errorf("ownership: create folder: %w", err)
	}
	entries, err := os.ReadDir(l.root)
	if err != nil {
		return nil, fmt.Errorf("ownership: read folder: %w", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(l.root, e.Name())
		r, err := l.readFile(path)
		if err == nil && r.UID+".json" != e.Name() {
			err = errors.New("uid does not match the file name")
		}
		if err != nil {
			log.Printf("ownership: skipping %s: %v", path, err)
			continue
		}
		l.byUID[r.UID] = &r
		l.byID[r.ID] = r.UID
	}
	return l, nil
}

func (l *Ledger) readFile(path string) (Row, error) {
	var r Row
	raw, err := os.ReadFile(path)
	if err != nil {
		return r, err
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return r, fmt.Errorf("corrupt json: %w", err)
	}
	if env.Sealed != "" {
		if l.key == nil {
			return r, errors.New("file is sealed but the ledger has no key")
		}
		if raw, err = secfile.Decrypt([]byte(env.Sealed), l.key); err != nil {
			return r, fmt.Errorf("cannot open sealed row: %w", err)
		}
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return r, fmt.Errorf("corrupt row: %w", err)
	}
	if r.ID == "" || r.UID == "" {
		return r, errors.New("row has no id or uid")
	}
	return r, nil
}

func (l *Ledger) writeFile(r Row) error {
	payload, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if l.key != nil {
		sealed, err := secfile.Encrypt(payload, l.key)
		if err != nil {
			return fmt.Errorf("seal: %w", err)
		}
		payload, err = json.MarshalIndent(envelope{
			Version: 1,
			Meta: metadata{Kind: r.Kind, State: r.State, ID: r.ID, UID: r.UID,
				CreatedAt: r.CreatedAt, EndedAt: r.EndedAt, RemovedAt: r.RemovedAt},
			Sealed: string(sealed),
		}, "", "  ")
		if err != nil {
			return err
		}
	}
	return secfile.WriteFile(filepath.Join(l.root, r.UID+".json"), payload, 0o600, nil)
}

// Register writes the row of a thing that is about to be made, as alive.
// The ledger assigns id, uid, state and times.
func (l *Ledger) Register(in Row) (Row, error) {
	if l == nil {
		return Row{}, nil
	}
	r := in.clone()
	if err := r.check(); err != nil {
		return Row{}, err
	}
	if r.Machine == "" {
		r.Machine = l.opts.Machine
	}
	r.State, r.EndedAt, r.RemovedAt = StateAlive, nil, nil
	r.CreatedAt = time.Now().UTC()
	l.mu.Lock()
	defer l.mu.Unlock()
	r.UID = uuid.NewString()
	r.ID = l.newID(r.UID)
	if err := l.writeFile(r); err != nil {
		return Row{}, fmt.Errorf("ownership: write %s: %w", r.ID, err)
	}
	l.byUID[r.UID] = &r
	l.byID[r.ID] = r.UID
	l.audit(AuditCreated, r, "", r.CreatedBy.Actor)
	return r.clone(), nil
}

func (l *Ledger) newID(uid string) string {
	compact := strings.ReplaceAll(uid, "-", "")
	for n := 12; n < len(compact); n += 2 {
		if _, taken := l.byID["own-"+compact[:n]]; !taken {
			return "own-" + compact[:n]
		}
	}
	return "own-" + compact
}

// End marks that the row's owner ended. It also returns a work-to-keep row to ended.
func (l *Ledger) End(ref string) (Row, error) {
	return l.move(ref, StateEnded, []State{StateAlive, StateKeep}, func(r *Row, now time.Time) {
		if r.EndedAt == nil {
			r.EndedAt = &now
		}
		r.Evidence.Reason = ""
	})
}

// Keep marks an ended row as work to keep, with the guard's reason.
func (l *Ledger) Keep(ref, reason string) (Row, error) {
	return l.move(ref, StateKeep, []State{StateEnded}, func(r *Row, _ time.Time) {
		r.Evidence.Reason = reason
	})
}

// Remove marks an ended row as removed. RemovedCommit, Bytes and Reason are taken from ev.
func (l *Ledger) Remove(ref string, ev Evidence) (Row, error) {
	return l.move(ref, StateRemoved, []State{StateEnded}, func(r *Row, now time.Time) {
		r.RemovedAt = &now
		r.Evidence.RemovedCommit, r.Evidence.Bytes, r.Evidence.Reason = ev.RemovedCommit, ev.Bytes, ev.Reason
	})
}

// NeverMade closes an alive row whose thing could not be made.
func (l *Ledger) NeverMade(ref string) (Row, error) {
	return l.move(ref, StateRemoved, []State{StateAlive}, func(r *Row, now time.Time) {
		r.RemovedAt = &now
		r.Evidence.Reason = "never made"
	})
}

// A row already in the target state is returned unchanged, so a repeated release is not an error.
func (l *Ledger) move(ref string, to State, from []State, change func(*Row, time.Time)) (Row, error) {
	if l == nil {
		return Row{}, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	uid, ok := l.byID[ref]
	if !ok {
		uid = ref
	}
	cur := l.byUID[uid]
	if cur == nil {
		return Row{}, fmt.Errorf("%w: %q", ErrNotFound, ref)
	}
	if cur.State == to {
		return cur.clone(), nil
	}
	if !slices.Contains(from, cur.State) {
		return cur.clone(), fmt.Errorf("%w: %s is %s, not to %s", ErrMove, cur.ID, cur.State, to)
	}
	next := cur.clone()
	next.State = to
	change(&next, time.Now().UTC())
	if err := l.writeFile(next); err != nil {
		return cur.clone(), fmt.Errorf("ownership: write %s: %w", cur.ID, err)
	}
	l.byUID[uid] = &next
	l.audit(AuditUpdated, next, cur.State, "")
	return next.clone(), nil
}

func (l *Ledger) audit(action string, r Row, from State, actor string) {
	if l.opts.Audit == nil {
		return
	}
	if actor == "" {
		actor = "system"
	}
	d := map[string]any{"uid": r.UID, "id": r.ID, "kind": string(r.Kind), "state": string(r.State),
		"owner_level": string(r.Owner.Level), "owner_id": r.Owner.ID,
		"machine": r.Machine, "repository": r.Repository, "actor": actor}
	if from != "" {
		d["from"] = string(from)
	}
	if r.Evidence.Reason != "" {
		d["reason"] = r.Evidence.Reason
	}
	l.opts.Audit(action, r.Name, d)
}

// Under returns every row owned by the object or by anything below it, oldest first.
func (l *Ledger) Under(level Level, id string) []Row {
	at := Ref{Level: level, ID: id}
	return l.rows(func(r *Row) bool { return r.Owner == at || slices.Contains(r.Parents, at) })
}

// Named returns the rows not yet removed for one thing, oldest first.
func (l *Ledger) Named(kind Kind, repository, name string) []Row {
	return l.rows(func(r *Row) bool {
		return r.State != StateRemoved && r.Kind == kind && r.Repository == repository && r.Name == name
	})
}

func (l *Ledger) rows(match func(*Row) bool) []Row {
	if l == nil {
		return nil
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	var out []Row
	for _, r := range l.byUID {
		if match(r) {
			out = append(out, r.clone())
		}
	}
	slices.SortFunc(out, func(a, b Row) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}
