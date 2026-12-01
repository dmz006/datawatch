// Automation persistence — a SEPARATE store from Store so Automations'
// reads/writes don't serialize behind the single mutex guarding PRDs,
// stories, tasks and profiles. Same JSONL convention: one file, full
// rewrite on persist.

package autonomous

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/statuslog"
)

// maxMemberStageLen is the longest a member's Stage label may be, in runes.
const maxMemberStageLen = 64

// AutomationStore is the in-memory + JSONL-backed Automation store,
// persisted next to prds.jsonl as `automations.jsonl`.
type AutomationStore struct {
	mu          sync.Mutex // guards automations
	dir         string
	automations map[string]*Automation // keyed by Automation.ID
	// persistMu serializes file writes so concurrent persist calls don't
	// interleave on the same file (same full-rewrite approach as Store).
	persistMu sync.Mutex
	// lookupPRD resolves a member's PRD; kept here so validation that
	// needs a PRD can run without holding this store's mutex across the
	// main Store's mutex.
	lookupPRD func(id string) (*PRD, bool)
	// owner maps a member PRDID to the non-terminal Automation that owns
	// it (same rules as validateAutomationOwnership's ownerOf); guarded
	// by s.mu and kept in sync via rebuildIndexLocked.
	owner map[string]string
	// lookupPendingItem resolves a pending item member's item. It is set after
	// construction (SetPendingItemLookup) so NewAutomationStore keeps its
	// signature; guarded by s.mu.
	lookupPendingItem func(id string) (*PendingItem, bool)
	// itemOwner maps a pending item ID to the non-terminal Automation that
	// holds it as a member; guarded by s.mu, rebuilt with owner.
	itemOwner map[string]string
	// locks is the per-Automation serialization for the coordinator's
	// advance against concurrent edits (design doc "Edits racing an
	// advance"): each Automation gets its own mutex, keyed by ID, so two
	// different Automations never block each other. Guarded by s.mu.
	locks map[string]*sync.Mutex
	// objectTagDeriver, when wired (NewManager does), replaces an
	// Automation's SystemTags with the derived list on Create and Update
	// (see ObjectTagDeriver). A nil deriver leaves SystemTags untouched.
	objectTagDeriver ObjectTagDeriver
	// idLeftoversFn, wired by NewManager, scans for leftover work (id_alloc.go).
	idLeftoversFn func() idLeftovers
	// Written after persist, so a failed save leaves no history entry.
	statusLog *statuslog.Log
}

// NewAutomationStore opens (or creates) automations.jsonl under dir —
// the already-created <data_dir>/autonomous/ directory. A missing file
// means an empty store.
func NewAutomationStore(dir string, lookupPRD func(string) (*PRD, bool)) (*AutomationStore, error) {
	s := &AutomationStore{
		dir:         dir,
		automations: map[string]*Automation{},
		lookupPRD:   lookupPRD,
		owner:       map[string]string{},
		itemOwner:   map[string]string{},
		locks:       map[string]*sync.Mutex{},
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *AutomationStore) load() error {
	err := loadJSONL(filepath.Join(s.dir, "automations.jsonl"), func(line []byte) error {
		var a Automation
		if err := json.Unmarshal(line, &a); err != nil {
			return err
		}
		// Legacy records carry only the single cursor; seed the cursor set
		// from it so a linear Automation loads unchanged.
		if len(a.ActiveCursors) == 0 && a.CurrentMemberID != "" {
			a.ActiveCursors = []string{a.CurrentMemberID}
		}
		a.ActiveCursors = sortedUniqueStrings(a.ActiveCursors)
		s.automations[a.ID] = &a
		return nil
	})
	if err != nil {
		return err
	}
	s.rebuildIndexLocked()
	return nil
}

// rebuildIndexLocked rebuilds s.owner from s.automations: every loaded
// Automation that is not completed or cancelled owns each of its members'
// PRDs. The caller must hold s.mu.
func (s *AutomationStore) rebuildIndexLocked() {
	s.owner = map[string]string{}
	s.itemOwner = map[string]string{}
	for _, a := range s.automations {
		if a.Status == AutomationCompleted || a.Status == AutomationCancelled {
			continue
		}
		for _, m := range a.Members {
			if m.PRDID != "" {
				s.owner[m.PRDID] = a.ID
			}
			if m.PendingItemID != "" {
				s.itemOwner[m.PendingItemID] = a.ID
			}
		}
	}
}

// SetPendingItemLookup sets how a pending item member's item is resolved. It
// is set once, at start-up, by the Manager; NewAutomationStore keeps its
// signature.
func (s *AutomationStore) SetPendingItemLookup(lookup func(id string) (*PendingItem, bool)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lookupPendingItem = lookup
}

// pendingItemLookup returns the configured lookup (nil when none is set).
func (s *AutomationStore) pendingItemLookup() func(id string) (*PendingItem, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lookupPendingItem
}

// PendingItemOwnerOf returns the ID of the non-terminal Automation that holds
// the pending item as a member, or "" if none does.
func (s *AutomationStore) PendingItemOwnerOf(itemID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.itemOwner[itemID]
}

// lockFor returns the per-Automation mutex for id, creating it on first
// use under s.mu. Callers use it via WithLock; the s.mu hold is released
// before the caller acts, so fn can freely call Get/List/OwnerOf.
func (s *AutomationStore) lockFor(id string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.locks[id]
	if !ok {
		l = &sync.Mutex{}
		s.locks[id] = l
	}
	return l
}

// WithLock serializes fn under the per-Automation mutex for id, the shared
// lock the future coordinator's advance and the edit operations (insert,
// remove, reorder) take so a mid-flight edit and an advance cannot
// interleave on the same cursor. s.mu is never held while fn runs, so
// fn may call Get, List and OwnerOf. fn's error is returned unchanged.
func (s *AutomationStore) WithLock(id string, fn func() error) error {
	l := s.lockFor(id)
	l.Lock()
	defer l.Unlock()
	return fn()
}

// OwnerOf returns the ID of the non-terminal Automation that currently
// owns the PRD with prdID, or "" if none does — the store-side version of
// the ownerOf rule in validateAutomationOwnership.
func (s *AutomationStore) OwnerOf(prdID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.owner[prdID]
}

// nestingOwnerOf returns the ID of a non-terminal Automation that has a
// kind=automation member naming childID, or "" if none does — the store-side
// version of the nesting rule in validateAutomationNesting. It takes s.mu, so
// callers must not hold it.
func (s *AutomationStore) nestingOwnerOf(childID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.automations {
		if a.Status == AutomationCompleted || a.Status == AutomationCancelled {
			continue
		}
		for _, m := range a.Members {
			if m.kind() == MemberKindAutomation && m.AutomationID == childID {
				return a.ID
			}
		}
	}
	return ""
}

// normalizeMemberStages trims surrounding whitespace from every member's
// Stage label, so the stored form is canonical and an all-blank Stage is
// dropped by omitempty on the wire.
func normalizeMemberStages(a *Automation) {
	if a == nil {
		return
	}
	for i := range a.Members {
		a.Members[i].Stage = strings.TrimSpace(a.Members[i].Stage)
	}
}

// validateMemberStages enforces the Stage rules: a trimmed label of at most
// maxMemberStageLen runes containing no ':' and no newline; empty (unstaged)
// is always valid.
func validateMemberStages(a *Automation) error {
	for _, m := range a.Members {
		stage := strings.TrimSpace(m.Stage)
		if strings.Contains(stage, ":") {
			return fmt.Errorf("automation invalid: member %s stage %q must not contain ':'", m.ID, stage)
		}
		if strings.ContainsAny(stage, "\n\r") {
			return fmt.Errorf("automation invalid: member %s stage %q must not contain a newline", m.ID, stage)
		}
		if n := len([]rune(stage)); n > maxMemberStageLen {
			return fmt.Errorf("automation invalid: member %s stage must be at most %d characters, got %d", m.ID, maxMemberStageLen, n)
		}
	}
	return nil
}

// cloneAutomation returns a deep copy of a via a JSON round trip so
// callers cannot mutate store state through the copy; a nil Automation
// stays nil.
func cloneAutomation(a *Automation) *Automation {
	if a == nil {
		return nil
	}
	b, err := json.Marshal(a)
	if err != nil {
		panic(err) // Automations are plain data; marshaling cannot fail
	}
	var out Automation
	if err := json.Unmarshal(b, &out); err != nil {
		panic(err)
	}
	return &out
}

// Get returns a deep copy of the Automation with id; the second result
// reports whether it exists.
func (s *AutomationStore) Get(id string) (*Automation, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.automations[id]
	if !ok {
		return nil, false
	}
	return cloneAutomation(a), true
}

// List returns deep copies of all Automations, newest CreatedAt first.
func (s *AutomationStore) List() []*Automation {
	s.mu.Lock()
	n := len(s.automations)
	out := make([]*Automation, 0, n)
	for _, a := range s.automations {
		out = append(out, cloneAutomation(a))
	}
	s.mu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

// persist writes the in-memory state back as JSON-lines (full rewrite),
// the same approach as Store.persist.
func (s *AutomationStore) persist() error {
	s.mu.Lock()
	n := len(s.automations)
	snapshot := make([]*Automation, 0, n)
	for _, a := range s.automations {
		snapshot = append(snapshot, a)
	}
	s.mu.Unlock()

	s.persistMu.Lock()
	defer s.persistMu.Unlock()
	return writeJSONL(filepath.Join(s.dir, "automations.jsonl"), n, func(emit func(any) error) error {
		for _, a := range snapshot {
			if err := emit(a); err != nil {
				return err
			}
		}
		return nil
	})
}

// newAutomationID generates a short hex ID for an Automation (newProfileID
// already produces exactly 8 hex chars).
func newAutomationID() string {
	return newProfileID()
}

// Create inserts a new Automation in the draft state. Empty fields are
// defaulted (ID, member IDs, AddedAt/AddedBy, entry member) before
// validateAutomation and validateAutomationOwnership run; on success a deep
// clone of the stored Automation is returned. A persist failure rolls the
// in-memory change back and returns the persist error; validation errors
// are returned as-is.
func (s *AutomationStore) Create(a *Automation) (*Automation, error) {
	if a == nil {
		return nil, fmt.Errorf("automation invalid: nil Automation")
	}
	now := time.Now()
	if a.ID == "" {
		left := scanWith(s.idLeftoversFn)
		id, err := drawUnusedID(newAutomationID, func(id string) bool {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.automations[id] != nil || left.holds(id)
		})
		if err != nil {
			return nil, fmt.Errorf("new automation id: %w", err)
		}
		a.ID = id
	}
	usedMembers := automationMemberIDs(a)
	for i := range a.Members {
		m := &a.Members[i]
		if m.ID == "" {
			id, err := newMemberID(usedMembers)
			if err != nil {
				return nil, fmt.Errorf("new member id: %w", err)
			}
			m.ID = id
		}
		if m.AddedAt.IsZero() {
			m.AddedAt = now
		}
		if m.AddedBy == "" {
			m.AddedBy = "operator"
		}
		// A draft has started nothing: a caller cannot hand in a wait the
		// coordinator owns (see automation_decision_wait.go).
		m.QuestionID, m.WaitingForOperator = "", false
	}
	a.Status = AutomationDraft
	a.Version = 1
	a.CreatedAt = now
	a.UpdatedAt = now
	if a.EntryMemberID == "" && len(a.Members) > 0 {
		a.EntryMemberID = a.Members[0].ID
	}
	normalizeMemberStages(a)
	normalizeActiveCursors(a)
	if d := s.objectTagDeriver; d != nil {
		// Object system tags: the full derived list replaces the stored
		// one (no-op when equal), before validation and the persist.
		a.SystemTags = replaceSystemTags(a.SystemTags, d.ObjectTagsForAutomation(a))
	}
	if err := validateAutomation(a); err != nil {
		return nil, err
	}
	if err := validateMemberStages(a); err != nil {
		return nil, err
	}
	if err := validateAutomationOwnership(a, s.lookupPRD, s.OwnerOf); err != nil {
		return nil, err
	}
	if err := validatePendingItemOwnership(a, s.pendingItemLookup(), s.PendingItemOwnerOf); err != nil {
		return nil, err
	}
	if err := validateAutomationNesting(a, s.Get, s.nestingOwnerOf); err != nil {
		return nil, err
	}
	err := s.WithLock(a.ID, func() error {
		clone := cloneAutomation(a)
		s.mu.Lock()
		if s.automations[a.ID] != nil {
			// Never replace a record: checked under the same lock as the insert.
			s.mu.Unlock()
			return fmt.Errorf("409: automation id %s is already used", a.ID)
		}
		s.automations[a.ID] = clone
		if a.Status != AutomationCompleted && a.Status != AutomationCancelled {
			for _, m := range a.Members {
				if m.PRDID != "" {
					s.owner[m.PRDID] = a.ID
				}
				if m.PendingItemID != "" {
					s.itemOwner[m.PendingItemID] = a.ID
				}
			}
		}
		s.mu.Unlock()
		if err := s.persist(); err != nil {
			s.mu.Lock()
			delete(s.automations, a.ID)
			s.rebuildIndexLocked()
			s.mu.Unlock()
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out, _ := s.Get(a.ID)
	s.recordStatus(nil, out)
	return out, nil
}

// Update applies mutate to a copy of the Automation with id and stores the
// result, bumping Version by one and refreshing UpdatedAt. When
// expectedVersion is positive and differs from the current Version the call
// fails with `409: version mismatch` and the store is left unchanged;
// validateAutomation and validateAutomationOwnership re-run after the
// mutation. A missing Automation is a 404.
func (s *AutomationStore) Update(id string, expectedVersion int64, mutate func(*Automation) error) (*Automation, error) {
	var out *Automation
	err := s.WithLock(id, func() error {
		s.mu.Lock()
		existing, ok := s.automations[id]
		if !ok {
			s.mu.Unlock()
			return fmt.Errorf("404: automation %s not found", id)
		}
		clone := cloneAutomation(existing)
		s.mu.Unlock()

		if expectedVersion > 0 && clone.Version != expectedVersion {
			return fmt.Errorf("409: version mismatch: current version is %d", clone.Version)
		}
		if mutate != nil {
			if err := mutate(clone); err != nil {
				return err
			}
		}
		clone.ID = id // the store's identity cannot be renamed through mutate
		normalizeMemberStages(clone)
		normalizeActiveCursors(clone)
		if d := s.objectTagDeriver; d != nil {
			// Re-derive on every update: a membership or config change is
			// picked up here (the full derived list replaces the stored
			// one, no-op when equal) before the persist.
			clone.SystemTags = replaceSystemTags(clone.SystemTags, d.ObjectTagsForAutomation(clone))
		}
		if err := validateAutomation(clone); err != nil {
			return err
		}
		if err := validateMemberStages(clone); err != nil {
			return err
		}
		if err := validateAutomationOwnership(clone, s.lookupPRD, s.OwnerOf); err != nil {
			return err
		}
		if err := validatePendingItemOwnership(clone, s.pendingItemLookup(), s.PendingItemOwnerOf); err != nil {
			return err
		}
		if err := validateAutomationNesting(clone, s.Get, s.nestingOwnerOf); err != nil {
			return err
		}
		clone.Version = existing.Version + 1
		clone.UpdatedAt = time.Now()

		s.mu.Lock()
		s.automations[id] = clone
		s.rebuildIndexLocked()
		s.mu.Unlock()
		if err := s.persist(); err != nil {
			s.mu.Lock()
			s.automations[id] = existing
			s.rebuildIndexLocked()
			s.mu.Unlock()
			return err
		}
		s.recordStatus(existing, clone)
		out = cloneAutomation(clone)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SetObjectTagDeriver wires object-derived system tags into Create and
// Update: the Automation's SystemTags are replaced with the derived list
// before the write (see ObjectTagDeriver and replaceSystemTags).
func (s *AutomationStore) SetObjectTagDeriver(d ObjectTagDeriver) {
	s.objectTagDeriver = d
}

func (s *AutomationStore) SetStatusLog(l *statuslog.Log) {
	s.mu.Lock()
	s.statusLog = l
	s.mu.Unlock()
}

func (s *AutomationStore) recordStatus(old, cur *Automation) {
	s.mu.Lock()
	lg := s.statusLog
	s.mu.Unlock()
	if lg == nil {
		return
	}
	for _, e := range automationStatusEntries(old, cur) {
		if _, err := lg.Append(e); err != nil {
			fmt.Fprintf(os.Stderr, "[warn] automation store: status history append: %v\n", err)
		}
	}
}

func automationStatusEntries(old, cur *Automation) []statuslog.Entry {
	if old == nil && cur == nil {
		return nil
	}
	base := old
	if cur != nil {
		base = cur
	}
	parents := []statuslog.Parent{{Level: statuslog.LevelAutomation, ID: base.ID, Title: base.Name}}
	var out []statuslog.Entry
	switch {
	case old == nil:
		out = append(out, statuslog.Entry{Type: statuslog.TypeCreated, Level: statuslog.LevelAutomation, ObjectID: cur.ID, Title: cur.Name, NewValue: string(cur.Status)})
	case cur == nil:
		out = append(out, statuslog.Entry{Type: statuslog.TypeRemoved, Level: statuslog.LevelAutomation, ObjectID: old.ID, Title: old.Name, OldValue: string(old.Status)})
	case old.Status != cur.Status:
		out = append(out, statuslog.Entry{Type: statuslog.TypeStatus, Level: statuslog.LevelAutomation, ObjectID: cur.ID, Title: cur.Name, OldValue: string(old.Status), NewValue: string(cur.Status)})
	}

	if old != nil && cur != nil && old.EntryMemberID != cur.EntryMemberID {
		raw, _ := json.Marshal(map[string][2]string{"entry_member_id": {old.EntryMemberID, cur.EntryMemberID}})
		out = append(out, statuslog.Entry{Type: statuslog.TypePath, Level: statuslog.LevelAutomation, ObjectID: cur.ID, Title: cur.Name, Detail: raw})
	}

	prev := map[string]AutomationMember{}
	if old != nil {
		for _, m := range old.Members {
			prev[m.ID] = m
		}
	}
	seen := map[string]bool{}
	if cur != nil {
		for _, m := range cur.Members {
			seen[m.ID] = true
			p, existed := prev[m.ID]
			if !existed {
				out = append(out, statuslog.Entry{Type: statuslog.TypeCreated, Level: statuslog.LevelMember, ObjectID: memberObjectID(base.ID, m.ID), Parents: parents, NewValue: string(m.Status)})
				continue
			}
			if p.Status != m.Status {
				out = append(out, statuslog.Entry{Type: statuslog.TypeStatus, Level: statuslog.LevelMember, ObjectID: memberObjectID(base.ID, m.ID), Parents: parents, OldValue: string(p.Status), NewValue: string(m.Status)})
			}
			if detail, changed := memberPathDetail(p, m); changed {
				out = append(out, statuslog.Entry{Type: statuslog.TypePath, Level: statuslog.LevelMember, ObjectID: memberObjectID(base.ID, m.ID), Parents: parents, Detail: detail})
			}
		}
	}
	for id, p := range prev {
		if !seen[id] {
			out = append(out, statuslog.Entry{Type: statuslog.TypeRemoved, Level: statuslog.LevelMember, ObjectID: memberObjectID(base.ID, id), Parents: parents, OldValue: string(p.Status)})
		}
	}
	return out
}

type memberPathChange struct {
	OnComplete  [2]string   `json:"on_complete"`
	OnBlocked   [2]string   `json:"on_blocked"`
	OnFailed    [2]string   `json:"on_failed"`
	ForkMembers [2][]string `json:"fork_members"`
	JoinMembers [2][]string `json:"join_members"`
}

func memberPathDetail(old, cur AutomationMember) (json.RawMessage, bool) {
	if old.OnComplete == cur.OnComplete && old.OnBlocked == cur.OnBlocked && old.OnFailed == cur.OnFailed &&
		slices.Equal(old.ForkMembers, cur.ForkMembers) && slices.Equal(old.JoinMembers, cur.JoinMembers) {
		return nil, false
	}
	raw, _ := json.Marshal(memberPathChange{
		OnComplete:  [2]string{old.OnComplete, cur.OnComplete},
		OnBlocked:   [2]string{old.OnBlocked, cur.OnBlocked},
		OnFailed:    [2]string{old.OnFailed, cur.OnFailed},
		ForkMembers: [2][]string{old.ForkMembers, cur.ForkMembers},
		JoinMembers: [2][]string{old.JoinMembers, cur.JoinMembers},
	})
	return raw, true
}

// Delete removes the Automation with id. Only draft, completed and cancelled
// Automations may be deleted — a non-deletable status is a 409. The owner
// index drops the Automation's claims on persist success; a persist failure
// rolls the removal back.
func (s *AutomationStore) Delete(id string) error {
	return s.WithLock(id, func() error {
		s.mu.Lock()
		a, ok := s.automations[id]
		if !ok {
			s.mu.Unlock()
			return fmt.Errorf("404: automation %s not found", id)
		}
		switch a.Status {
		case AutomationDraft, AutomationCompleted, AutomationCancelled:
		default:
			s.mu.Unlock()
			return fmt.Errorf("409: automation is %s; only draft, completed or cancelled automations can be deleted", a.Status)
		}
		delete(s.automations, id)
		s.rebuildIndexLocked()
		s.mu.Unlock()

		if err := s.persist(); err != nil {
			s.mu.Lock()
			s.automations[id] = a
			s.rebuildIndexLocked()
			s.mu.Unlock()
			return err
		}
		s.recordStatus(a, nil)
		return nil
	})
}

// memberObjectID keys a member's history by its Automation: member IDs are
// only unique within one Automation, and imported graphs reuse them.
func memberObjectID(automationID, memberID string) string {
	return automationID + "/" + memberID
}
