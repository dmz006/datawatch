// BL24 — JSON-backed PRD/Story/Task/Learning persistence.
//
// One JSON-lines file per kind under <data_dir>/autonomous/. The
// store loads everything on construction (small dataset; if PRDs
// grow into the thousands, swap for SQLite via internal/memory).

package autonomous

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dmz006/datawatch/internal/statuslog"
)

// Store is the in-memory + JSONL-backed PRD/Story/Task/Learning store.
type Store struct {
	mu   sync.Mutex
	dir  string
	prds map[string]*PRD
	// savedStatus is the status each record was last saved, loaded or moved
	// with, so a save checks a move to blocked or finished, not an old record.
	savedStatus map[string]PRDStatus
	// sumIdx and rev back the summary index (summary_index.go); both are
	// guarded by mu.
	// listCalls counts ListPRDs calls, so a test can prove a read stayed on
	// the summary index.
	listCalls atomic.Uint64
	// recordReads counts every call that hands out a full record (GetPRD,
	// SnapshotPRD, ListPRDs, ListChildPRDs). Test-facing, like listCalls: a
	// summary-index read must leave it unchanged.
	recordReads atomic.Uint64
	sumIdx      map[string]SummaryEntry
	rev         uint64
	stories     map[string]*Story // keyed by Story.ID
	tasks       map[string]*Task  // keyed by Task.ID
	learnings   []Learning
	// BL303 S2 — guardrail profiles
	profiles map[string]*GuardrailProfile
	// BL410 Phase 1 — retry profiles
	retryProfiles map[string]*RetryProfile
	// managed tags
	tags map[string]*Tag

	// rec is the per-PRD record layout state (store_records.go).
	rec prdRecords

	// Both are guarded by mu; logged is keyed by Automaton id.
	statusLog *statuslog.Log
	logged    map[string]map[historyKey]historyObject

	// archiveSessionOpen reports whether a session id names a live session;
	// the archive refuses an Automaton that has one. archiveHook is test-only:
	// it is called after each archive stage and an error stops the archive
	// there, as an interrupt would. archiveBackupHook is test-only too.
	archiveSessionOpen func(sessionID string) bool
	archiveHook        func(stage string) error
	archiveBackupHook  func(dst string)

	// SavePRDFailHook is test-only: when set and it returns true for a PRD,
	// SavePRD rejects the save with an error. Nil in production — behavior
	// is unchanged when unset.
	SavePRDFailHook func(prd *PRD) bool

	// taskSaveHook is test-only: it runs before mutateTaskSaved saves, with
	// the changed task.
	taskSaveHook func(t *Task)
	// mutateSaveHook is test-only: it runs before MutatePRD saves, with the
	// changed record and the store lock held.
	mutateSaveHook func(p *PRD)
	// createdHook is told of each new Automaton once it is saved, without mu held.
	createdHook func(id string)

	// objectTagDeriver, when wired (NewManager does), re-derives the
	// object system tags under the live tags.placement block and replaces
	// the record's SystemTags on SavePRD/SaveTask (see ObjectTagDeriver).
	// Nil stores leave SystemTags untouched.
	objectTagDeriver ObjectTagDeriver

	// idRootsFn, wired by NewManager, names where leftover work of an earlier
	// id can be (id_alloc.go). Nil stores check their own records only.
	idRootsFn func() idRoots
}

// NewStore opens (or creates) the JSONL files under dir/autonomous/.
func NewStore(dataDir string) (*Store, error) {
	root := filepath.Join(dataDir, "autonomous")
	if err := os.MkdirAll(root, 0755); err != nil {
		return nil, fmt.Errorf("mkdir %s: %w", root, err)
	}
	s := &Store{
		dir:           root,
		prds:          map[string]*PRD{},
		savedStatus:   map[string]PRDStatus{},
		stories:       map[string]*Story{},
		tasks:         map[string]*Task{},
		profiles:      map[string]*GuardrailProfile{},
		retryProfiles: map[string]*RetryProfile{},
		tags:          map[string]*Tag{},
		rec:           newPRDRecords(),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	for id, p := range s.prds {
		s.savedStatus[id] = p.Status
	}
	return s, nil
}

// SetObjectTagDeriver wires object-derived system tags into this store's
// save paths: SavePRD and SaveTask replace the record's SystemTags with
// the derived list before the write (see ObjectTagDeriver and
// replaceSystemTags). A nil deriver leaves SystemTags exactly as held —
// the behaviour of any store the Manager does not wire.
func (s *Store) SetObjectTagDeriver(d ObjectTagDeriver) {
	s.objectTagDeriver = d
}

func (s *Store) setCreatedHook(fn func(id string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.createdHook = fn
}

// CreatePRD generates an ID, persists, and returns the new PRD.
func (s *Store) CreatePRD(spec, projectDir, backend, model string, effort Effort) (*PRD, error) {
	return s.CreatePRDWithParent(spec, projectDir, backend, model, effort, "", "", 0)
}

// CreatePRDWithParent (BL191 Q4, v5.9.0) is the recursion-aware sibling
// of CreatePRD. parentPRDID + parentTaskID are empty strings + depth=0
// for root PRDs; child PRDs spawned by Task.SpawnPRD set them so the
// genealogy tree is queryable and the recursion-depth check has data.
func (s *Store) CreatePRDWithParent(spec, projectDir, backend, model string, effort Effort, parentPRDID, parentTaskID string, depth int) (*PRD, error) {
	if strings.TrimSpace(spec) == "" {
		return nil, fmt.Errorf("spec required")
	}
	left := s.idLeftovers(projectDir)
	var prd *PRD
	var created func(id string)
	// Deferred before the unlock so that it runs after it: the hook reads the store.
	defer func() {
		if created != nil {
			created(prd.ID)
		}
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	id, err := s.unusedIDLocked(newID, left, nil)
	if err != nil {
		return nil, fmt.Errorf("new automaton id: %w", err)
	}
	prd = &PRD{
		ID:           id,
		Spec:         spec,
		ProjectDir:   projectDir,
		Backend:      backend,
		Model:        model,
		Effort:       effort,
		Status:       PRDDraft,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
		ParentPRDID:  parentPRDID,
		ParentTaskID: parentTaskID,
		Depth:        depth,
	}
	s.prds[prd.ID] = prd
	s.savedStatus[prd.ID] = prd.Status
	if err := s.persistPRD(prd.ID); err != nil {
		return nil, err
	}
	created = s.createdHook
	return prd, nil
}

// ListChildPRDs returns every PRD whose ParentPRDID == prdID, oldest-
// first. BL191 Q4 (v5.9.0). Used by GET /api/autonomous/prds/{id}/children
// and the chat verb to surface the genealogy tree.
func (s *Store) ListChildPRDs(prdID string) []*PRD {
	s.recordReads.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*PRD
	for _, p := range s.prds {
		if p.ParentPRDID == prdID {
			out = append(out, p)
		}
	}
	// Stable order: oldest first.
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].CreatedAt.Before(out[i].CreatedAt) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// DeletePRD (v5.19.0) hard-deletes a PRD from the in-memory map +
// JSONL store. Used by the PWA + CLI to permanently remove a
// cancelled / completed / archived PRD that the operator no longer
// wants cluttering the list. Distinct from Cancel which only flips
// Status to PRDCancelled. Removes children too (recursion-aware).
func (s *Store) DeletePRD(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.prds[id]; !ok {
		return fmt.Errorf("prd %q not found", id)
	}
	// Walk descendants and remove them too — orphan child PRDs would
	// be confusing with a dangling parent_prd_id pointer.
	toRemove := []string{id}
	for changed := true; changed; {
		changed = false
		for cid, c := range s.prds {
			for _, p := range toRemove {
				if c.ParentPRDID == p {
					already := false
					for _, q := range toRemove {
						if q == cid {
							already = true
							break
						}
					}
					if !already {
						toRemove = append(toRemove, cid)
						changed = true
					}
				}
			}
		}
	}
	for _, p := range toRemove {
		delete(s.prds, p)
		// Drop child Story / Task index entries to keep the in-memory
		// indexes consistent with the JSONL.
		for sid, st := range s.stories {
			if st.PRDID == p {
				delete(s.stories, sid)
			}
		}
		for tid, t := range s.tasks {
			if t.PRDID == p {
				delete(s.tasks, tid)
			}
		}
	}
	return s.persistDeleted(toRemove...)
}

// UpdatePRDFields (v5.19.0) edits PRD-level fields (Title, Spec) on
// a non-running PRD. Status, ParentPRDID, ChildPRDID, Depth, IsTemplate
// are NOT editable — those are managed by the lifecycle. Returns the
// updated PRD. Refuses to edit a PRD that's currently `running` to
// avoid racing the executor walk.
func (s *Store) UpdatePRDFields(id, title, spec string) (*PRD, error) {
	return s.updatePRDFields(id, title, spec, titleMarkKeep, 0)
}

// UpdatePRDFieldsDatawatch is UpdatePRDFields for a title datawatch itself
// writes (a defect batch or a tiny-fix Automaton), not one a person typed. A
// non-blank title it writes is never marked typed, and a typed mark the record
// held is cleared, so planning can name the Automaton again. The title and its
// kind are saved in one write.
func (s *Store) UpdatePRDFieldsDatawatch(id, title, spec string) (*PRD, error) {
	return s.updatePRDFields(id, title, spec, titleMarkDatawatch, 0)
}

// titleMark says how a title write sets TitleKind. It is applied inside the
// same locked write that saves the title, so a forced stop can never leave a
// new title saved without its kind.
type titleMark int

const (
	// titleMarkKeep leaves TitleKind as it is (UpdatePRDFields).
	titleMarkKeep titleMark = iota
	// titleMarkEdit is an operator's edit: a changed title is typed, a blank
	// one clears a typed mark, and a title resent unchanged keeps its kind.
	titleMarkEdit
	// titleMarkDatawatch is a title datawatch writes: a non-blank one is never
	// typed and clears a typed mark.
	titleMarkDatawatch
)

// updatePRDFields sets the title and spec of a non-running PRD and applies
// mark to its TitleKind, then saves once. Title, kind and revision reach disk
// together. A title write that marks the record bumps its revision, as
// SavePRD did before the kind moved into this write.
func (s *Store) updatePRDFields(id, title, spec string, mark titleMark, expectedRev int) (*PRD, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.prds[id]
	if !ok {
		return nil, fmt.Errorf("prd %q not found", id)
	}
	if p.Status == PRDRunning {
		return nil, fmt.Errorf("prd %q is running; cancel first", id)
	}
	if expectedRev != 0 && p.Rev != expectedRev {
		return nil, ErrPRDStale
	}
	before := p.Title
	if title != "" {
		p.Title = title
	}
	if spec != "" {
		p.Spec = spec
	}
	switch mark {
	case titleMarkEdit:
		switch trimmed := strings.TrimSpace(title); {
		case trimmed == "":
			if title != "" && p.TitleKind == TitleKindTyped {
				p.TitleKind = ""
			}
		case trimmed != strings.TrimSpace(before):
			p.TitleKind = TitleKindTyped
		}
		p.Rev++
	case titleMarkDatawatch:
		if strings.TrimSpace(title) != "" && p.TitleKind == TitleKindTyped {
			p.TitleKind = ""
		}
		p.Rev++
	}
	p.UpdatedAt = time.Now()
	if err := s.persistPRD(id); err != nil {
		return nil, err
	}
	return p, nil
}

// SavePRD upserts.
//
// The record keeps the newest maxDecisionsPerPRD decisions so it cannot grow to
// megabytes; the rows over the cap are first written to the history file.
func (s *Store) SavePRD(p *PRD) error {
	return s.savePRD(p, true)
}

// savePRD is SavePRD. Without touch the record keeps its updated time.
func (s *Store) savePRD(p *PRD, touch bool) error {
	d := s.objectTagDeriver
	var derived []string
	if d != nil {
		// Object system tags: derived before the lock (the fact read is
		// a store read and must not run under s.mu). The full derived
		// list replaces the stored one below — no-op when equal — with
		// the assignment inside the lock so it is ordered against the
		// persist encode of this PRD.
		derived = d.ObjectTagsForPRD(p)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.SavePRDFailHook != nil && s.SavePRDFailHook(p) {
		return errors.New("SavePRD: forced failure (test hook)")
	}
	if err := s.refuseDroppedBlockReason(p); err != nil {
		return err
	}
	if err := settleFinishAndBlock(p, s.savedStatus[p.ID]); err != nil {
		return err
	}
	if d != nil {
		p.SystemTags = replaceSystemTags(p.SystemTags, derived)
	}
	if touch {
		p.UpdatedAt = time.Now()
	}
	window, held := s.rec.decWindow[p.ID]
	cut, err := s.settleDecisionsLocked(p)
	if err != nil {
		return err
	}
	clearStaleBlockedReason(p)
	p.NotifyEventsEffective = nil // computed read-time view; never persisted
	p.Rev++
	s.prds[p.ID] = p
	s.savedStatus[p.ID] = p.Status
	if err := s.persistPRD(p.ID); err != nil {
		// A caller may put its old log back, so the entries cut here are the record's again.
		s.unsettleDecisionsLocked(p.ID, window, held, cut)
		return err
	}
	return nil
}

// ErrPRDStale (BL451) is returned by CommitPRDIfRev when the PRD's Rev
// moved since the caller read it, or when mutate declined the change.
var ErrPRDStale = errors.New("prd modified concurrently")

// CommitPRDIfRev (BL451) applies mutate to the stored PRD and persists
// it only if p.Rev still equals expectedRev, holding s.mu throughout.
// If mutate returns false nothing is persisted and ErrPRDStale is
// returned, letting callers re-validate invariants under the lock.
// GetPRD returns the shared stored pointer, so mutate must be the only
// place the guarded change is applied.
func (s *Store) CommitPRDIfRev(id string, expectedRev int, mutate func(p *PRD) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.prds[id]
	if !ok {
		return fmt.Errorf("prd %q not found", id)
	}
	if p.Rev != expectedRev {
		return ErrPRDStale
	}
	prevStatus, prevReason, prevFinished := p.Status, p.BlockedReason, p.FinishedAt
	if !mutate(p) {
		return ErrPRDStale
	}
	if err := s.refuseDroppedBlockReason(p); err != nil {
		p.Status, p.BlockedReason, p.FinishedAt = prevStatus, prevReason, prevFinished
		return err
	}
	if err := settleFinishAndBlock(p, s.savedStatus[id]); err != nil {
		p.Status, p.BlockedReason, p.FinishedAt = prevStatus, prevReason, prevFinished
		return err
	}
	s.savedStatus[id] = p.Status
	p.UpdatedAt = time.Now()
	if _, err := s.settleDecisionsLocked(p); err != nil {
		return err
	}
	clearStaleBlockedReason(p)
	p.NotifyEventsEffective = nil // computed read-time view; never persisted
	p.Rev++
	return s.persistPRD(id)
}

func (s *Store) refuseDroppedBlockReason(p *PRD) error {
	if blockedWithNoReason(p) && s.savedStatus[p.ID] == PRDBlocked && !s.sumIdx[p.ID].blockedNoReason {
		return fmt.Errorf("prd %q: refusing to save status blocked with no reason", p.ID)
	}
	return nil
}

// settleFinishAndBlock checks a move against prev, the status the record was
// last saved with; an old record that is already blocked or finished saves as is.
func settleFinishAndBlock(p *PRD, prev PRDStatus) error {
	if p.Status == PRDBlocked && prev != PRDBlocked && strings.TrimSpace(p.BlockedReason) == "" {
		return fmt.Errorf("prd %q: refusing to save status blocked with no reason", p.ID)
	}
	if finishedPRDStatus(p.Status) {
		if p.FinishedAt == nil && !finishedPRDStatus(prev) {
			now := time.Now()
			p.FinishedAt = &now
		}
	} else {
		p.FinishedAt = nil
	}
	return nil
}

func blockedWithNoReason(p *PRD) bool {
	return p.Status == PRDBlocked && strings.TrimSpace(p.BlockedReason) == ""
}

// blockedReasonOr returns reason, or a plain sentence naming writer when the
// writer had none, so the store never has to refuse a block that must happen.
func blockedReasonOr(reason, writer string) string {
	if strings.TrimSpace(reason) != "" {
		return reason
	}
	return "blocked: no reason was recorded by " + writer
}

// clearStaleBlockedReason empties BlockedReason unless the PRD is blocked,
// so a reason from an earlier block never outlives that block.
func clearStaleBlockedReason(p *PRD) {
	if p.Status != PRDBlocked {
		p.BlockedReason = ""
	}
}

// PRDRev (BL451) returns the PRD's current revision under the lock.
func (s *Store) PRDRev(id string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.prds[id]
	if !ok {
		return 0, false
	}
	return p.Rev, true
}

// GetPRD by ID; returns false on miss. The result is the live *PRD held
// in the store, so callers that mutate it and then SavePRD keep working,
// but it must not be read concurrently with executor writes; read-only
// callers that may overlap a running executor should use SnapshotPRD.
func (s *Store) GetPRD(id string) (*PRD, bool) {
	s.recordReads.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.prds[id]
	return p, ok
}

// SnapshotPRD returns a deep copy of the PRD (stories, tasks and every
// nested slice, map and pointer) taken under the store lock; returns false
// on miss. The copy shares nothing with the stored PRD, so it is safe to
// read after the call returns and mutating it never alters the store.
func (s *Store) SnapshotPRD(id string) (*PRD, bool) {
	s.recordReads.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.prds[id]
	if !ok {
		return nil, false
	}
	return deepCopyPRD(p), true
}

// deepCopyPRD copies p including all reachable exported slices, maps and
// pointers. Unexported fields (e.g. time.Time internals) are copied by value.
func deepCopyPRD(p *PRD) *PRD {
	out := new(PRD)
	deepCopyValue(reflect.ValueOf(out).Elem(), reflect.ValueOf(p).Elem())
	return out
}

func deepCopyValue(dst, src reflect.Value) {
	switch src.Kind() {
	case reflect.Struct:
		dst.Set(src) // by-value copy covers unexported fields
		for i := 0; i < src.NumField(); i++ {
			if src.Type().Field(i).IsExported() {
				deepCopyValue(dst.Field(i), src.Field(i))
			}
		}
	case reflect.Slice:
		if src.IsNil() {
			return
		}
		dst.Set(reflect.MakeSlice(src.Type(), src.Len(), src.Len()))
		for i := 0; i < src.Len(); i++ {
			deepCopyValue(dst.Index(i), src.Index(i))
		}
	case reflect.Map:
		if src.IsNil() {
			return
		}
		dst.Set(reflect.MakeMapWithSize(src.Type(), src.Len()))
		for _, k := range src.MapKeys() {
			v := reflect.New(src.Type().Elem()).Elem()
			deepCopyValue(v, src.MapIndex(k))
			dst.SetMapIndex(k, v)
		}
	case reflect.Pointer:
		if src.IsNil() {
			return
		}
		dst.Set(reflect.New(src.Type().Elem()))
		deepCopyValue(dst.Elem(), src.Elem())
	case reflect.Interface:
		if src.IsNil() {
			return
		}
		v := reflect.New(src.Elem().Type()).Elem()
		deepCopyValue(v, src.Elem())
		dst.Set(v)
	default:
		dst.Set(src)
	}
}

// ListPRDCalls reports how many times ListPRDs has been called. A read that
// the summary index answers must leave it unchanged.
func (s *Store) ListPRDCalls() uint64 { return s.listCalls.Load() }

// RecordReadCalls reports how many times a full Automaton record was handed
// out (GetPRD, SnapshotPRD, ListPRDs, ListChildPRDs). A roll-up or list read
// answered from the summary index must leave it unchanged.
func (s *Store) RecordReadCalls() uint64 { return s.recordReads.Load() }

// ListPRDs returns all PRDs newest-first.
func (s *Store) ListPRDs() []*PRD {
	s.listCalls.Add(1)
	s.recordReads.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*PRD, 0, len(s.prds))
	for _, p := range s.prds {
		out = append(out, p)
	}
	// Newest first.
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].CreatedAt.After(out[i].CreatedAt) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// ListTasks returns pointers to every task the store holds, newest PRD
// first for stable ordering. It is the enumeration the tag sweep uses to
// re-derive the object system tags of existing task records;
// Store's tasks map has no other read API.
func (s *Store) ListTasks() []*Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		out = append(out, t)
	}
	return out
}

// storiesSnapshot returns copies of the stories the store holds for prdID,
// as persisted (used to verify a decompose actually stored its stories).
func (s *Store) storiesSnapshot(prdID string) []Story {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Story
	for _, st := range s.stories {
		if st.PRDID == prdID {
			out = append(out, *st)
		}
	}
	return out
}

// SetStories replaces a PRD's story list (post-decompose).
func (s *Store) SetStories(prdID string, stories []Story) error {
	return s.setStoriesIf(prdID, stories, nil)
}

// setStoriesIf is SetStories that stores nothing, and returns errPlanRunEnded,
// unless allowed (nil: always) holds under the store lock.
func (s *Store) setStoriesIf(prdID string, stories []Story, allowed func() bool) error {
	carried, missing := planIDs(stories)
	var left idLeftovers
	if missing {
		left = s.idLeftovers()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if allowed != nil && !allowed() {
		return errPlanRunEnded
	}
	prd, ok := s.prds[prdID]
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	// Re-id each story + child task to ensure uniqueness across PRDs.
	// (local mutation only — the store maps are untouched until the full
	// validation pass below succeeds).
	for i := range stories {
		if stories[i].ID == "" {
			id, err := s.unusedIDLocked(newID, left, carried)
			if err != nil {
				return fmt.Errorf("new story id: %w", err)
			}
			stories[i].ID, carried[id] = id, true
		}
		stories[i].PRDID = prdID
		stories[i].CreatedAt = time.Now()
		stories[i].UpdatedAt = time.Now()
		// B95: LLM output may include a "status" field (e.g. "running") that is
		// not a valid initial StoryStatus. Force all freshly-set stories to
		// StoryPending so the executor's transition guard always applies cleanly.
		stories[i].Status = StoryPending
		for j := range stories[i].Tasks {
			if stories[i].Tasks[j].ID == "" {
				id, err := s.unusedIDLocked(newID, left, carried)
				if err != nil {
					return fmt.Errorf("new task id: %w", err)
				}
				stories[i].Tasks[j].ID, carried[id] = id, true
			}
			stories[i].Tasks[j].StoryID = stories[i].ID
			stories[i].Tasks[j].PRDID = prdID
			stories[i].Tasks[j].CreatedAt = time.Now()
			stories[i].Tasks[j].UpdatedAt = time.Now()
		}
	}
	// v8.36.5 — resolve DependsOn from decompose's LLM-output titles to real
	// IDs, now that every story/task above has one. DependsOn is documented
	// as "other Task/Story IDs" and every consumer (topoSort, the
	// sequential/concurrent executor paths) compares it against IDs — but
	// the decompose LLM can only ever reference a sibling by its title (or a
	// positional code; IDs don't exist until this exact function assigns
	// them), so an unresolved DependsOn entry silently never matched
	// anything. Found live on PRD a2833a5e: this meant dependency ordering
	// had never actually been enforced — topoSort treated every task as
	// having no real dependency edges, executing in ID-sort order, which
	// happens to approximate decompose's own sequence closely enough that
	// the gap went unnoticed until a cancelled task's dependent proceeded
	// without it. Resolution itself lives in resolveDependsOn (extracted
	// v8.36.6 for reuse by RepairDependsOn).
	//
	// Full validation pass BEFORE mutating the store maps: if any entry is
	// unresolvable or the resolved plan contains a dependency cycle, reject
	// the whole plan and persist nothing.
	if err := resolveDependsOn(stories, s.stories, s.tasks); err != nil {
		return err
	}
	for i := range stories {
		s.stories[stories[i].ID] = &stories[i]
		for j := range stories[i].Tasks {
			s.tasks[stories[i].Tasks[j].ID] = &stories[i].Tasks[j]
		}
	}
	prd.Story = stories
	prd.PlanRanAt = planNotRun() // a new plan has not run
	prd.RunBaselineStarted, prd.RunBaselineLost = false, false
	prd.UpdatedAt = time.Now()
	return s.persistPRD(prdID)
}

// dependsOnReStoryTask matches a positional "sN-tM" reference (the Mth task
// of the Nth story, 1-based)
var dependsOnReStoryTask = regexp.MustCompile(`^s([1-9][0-9]*)-t([1-9][0-9]*)$`)

// dependsOnReStory matches a positional "sN" reference (the Nth story, 1-based)
var dependsOnReStory = regexp.MustCompile(`^s([1-9][0-9]*)$`)

// dependsOnRePlainNumber matches a bare numeric reference (the Nth story, 1-based)
var dependsOnRePlainNumber = regexp.MustCompile(`^[1-9][0-9]*$`)

// resolveDependsOn validates and rewrites each DependsOn entry of the given
// stories (which must already have real IDs assigned) into a real ID, and
// rejects the plan if any entry cannot be resolved or if the resolved plan
// contains a dependency cycle entirely within its own IDs.
//
// Each entry is trimmed of surrounding whitespace, then resolved in this
// precedence:
//  1. already a known story ID (story-level entry) or task ID (task-level
//     entry) in the store's maps — kept as-is;
//  2. a sibling story title (story-level) or sibling task title (task-level)
//     from the same plan — that sibling's real ID. Task-level entries match
//     task titles only, as before. (Interpretation documented here for the
//     live-observed case on PRD a2833a5e, where decompose's LLM output came
//     back with sibling titles rather than IDs.) A title that two or more
//     of those siblings share is AMBIGUOUS and rejects the whole plan: no
//     one of them is ever picked;
//  3. a positional code, 1-based against the order of the stories slice
//     being stored: "sN-tM" is the Mth task of the Nth story, "sN" is the
//     Nth story, and bare number N is the Nth story at BOTH the story and
//     the task level (a task may depend on an earlier story's completion);
//  4. anything else — including positional codes out of range for this plan
//     (N or M below 1, or past the last story/task) — is UNSRESOLVED and
//     the whole plan is rejected with an error naming the exact raw entry
//     and its owner story/task.
//
// After resolution, edges whose both endpoints are within this plan's own
// story+task ID set are checked for cycles; edges pointing outside the
// plan are ignored. A cycle rejects the plan with the cycle members named.
//
// Shared by SetStories (fresh decompose output — a rejection means nothing
// was ever stored or persisted) and RepairDependsOn (existing PRDs whose
// SetStories call predates the v8.36.5 fix and are still stuck with raw
// titles).
func resolveDependsOn(stories []Story, storyByID map[string]*Story, taskByID map[string]*Task) error {
	taskIDByTitle := make(map[string]string, len(taskByID))
	storyIDByTitle := make(map[string]string, len(stories))
	// How many stories and tasks of this plan carry each title: a title more
	// than one of them carries cannot name a dependency.
	storiesTitled := make(map[string]int, len(stories))
	tasksTitled := make(map[string]int, len(taskByID))
	// The ids of the plan being resolved. The store maps only hold plans that
	// are already stored, so an entry that names an id inside this very plan
	// (the task templates build theirs from real ids) is matched here.
	planStoryIDs := make(map[string]bool, len(stories))
	planTaskIDs := make(map[string]bool, len(taskByID))
	for i := range stories {
		storyIDByTitle[stories[i].Title] = stories[i].ID
		storiesTitled[stories[i].Title]++
		if stories[i].ID != "" {
			planStoryIDs[stories[i].ID] = true
		}
		for j := range stories[i].Tasks {
			taskIDByTitle[stories[i].Tasks[j].Title] = stories[i].Tasks[j].ID
			tasksTitled[stories[i].Tasks[j].Title]++
			if stories[i].Tasks[j].ID != "" {
				planTaskIDs[stories[i].Tasks[j].ID] = true
			}
		}
	}

	// resolve maps one raw entry to its real ID, applying the precedence
	// described above; storyLevel selects the known-ID map and the
	// sibling-title map, positional codes work at both levels. owner names
	// the story or task that carries the entry, for the error.
	resolve := func(raw, owner string, storyLevel bool) (string, error) {
		e := strings.TrimSpace(raw)
		titled, idByTitle, kind := tasksTitled, taskIDByTitle, "tasks"
		if storyLevel {
			titled, idByTitle, kind = storiesTitled, storyIDByTitle, "stories"
			if _, ok := storyByID[e]; ok || planStoryIDs[e] {
				return e, nil
			}
		} else if _, ok := taskByID[e]; ok || planTaskIDs[e] {
			return e, nil
		}
		if n := titled[e]; n > 1 {
			return "", fmt.Errorf("ambiguous depends_on entry %q on %s: %d %s share that title; name one by its ID or position", raw, owner, n, kind)
		}
		if id, ok := idByTitle[e]; ok {
			return id, nil
		}
		if id, ok := positionalDependsOn(e, stories); ok {
			return id, nil
		}
		return "", fmt.Errorf("unresolvable depends_on entry %q on %s", raw, owner)
	}

	for i := range stories {
		for k, dep := range stories[i].DependsOn {
			id, err := resolve(dep, "story "+quote(stories[i].Title), true)
			if err != nil {
				return err
			}
			stories[i].DependsOn[k] = id
		}
		for j := range stories[i].Tasks {
			for k, dep := range stories[i].Tasks[j].DependsOn {
				id, err := resolve(dep, "task "+quote(stories[i].Tasks[j].Title), false)
				if err != nil {
					return err
				}
				stories[i].Tasks[j].DependsOn[k] = id
			}
		}
	}
	if cyc := dependsOnCycle(stories); cyc != "" {
		return fmt.Errorf("depends_on cycle: %s", cyc)
	}
	return nil
}

// quote wraps a name for use inside an error message.
func quote(s string) string { return fmt.Sprintf("%q", s) }

// positionalDependsOn resolves a positional code ("sN-tM" -> the Mth task
// of the Nth story, "sN" or bare number N -> the Nth story) against the
// stored story order; (ok) is false when the code is out of range.
func positionalDependsOn(ref string, stories []Story) (string, bool) {
	if m := dependsOnReStoryTask.FindStringSubmatch(ref); m != nil {
		n, _ := strconv.Atoi(m[1])
		mm, _ := strconv.Atoi(m[2])
		if n >= 1 && n <= len(stories) && mm <= len(stories[n-1].Tasks) {
			return stories[n-1].Tasks[mm-1].ID, true
		}
		return "", false
	}
	if m := dependsOnReStory.FindStringSubmatch(ref); m != nil {
		n, _ := strconv.Atoi(m[1])
		if n >= 1 && n <= len(stories) {
			return stories[n-1].ID, true
		}
		return "", false
	}
	if dependsOnRePlainNumber.MatchString(ref) {
		n, err := strconv.Atoi(ref)
		if err == nil && n >= 1 && n <= len(stories) {
			return stories[n-1].ID, true
		}
	}
	return "", false
}

// dependsOnCycle returns "A -> B -> A" describing any dependency cycle
// entirely within this plan's own story+task IDs, or "" if there is none.
// Edges whose target is outside the plan's ID set are ignored: after
// resolution every in-plan entry is a real ID, so a missing match means the
// edge points at something outside this plan and can't form a cycle among
// in-plan members.
func dependsOnCycle(stories []Story) string {
	inPlan := make(map[string]bool)
	adj := make(map[string][]string)
	for i := range stories {
		inPlan[stories[i].ID] = true
		for j := range stories[i].Tasks {
			inPlan[stories[i].Tasks[j].ID] = true
		}
	}
	addEdge := func(from, to string) {
		if inPlan[to] {
			adj[from] = append(adj[from], to)
		}
	}
	for i := range stories {
		for _, d := range stories[i].DependsOn {
			addEdge(stories[i].ID, d)
		}
		for j := range stories[i].Tasks {
			for _, d := range stories[i].Tasks[j].DependsOn {
				addEdge(stories[i].Tasks[j].ID, d)
			}
		}
	}

	const (
		white, gray, black = 0, 1, 2
	)
	color := make(map[string]int)
	var stack []string
	var cycle []string
	var dfs func(n string) bool
	dfs = func(n string) bool {
		color[n] = gray
		stack = append(stack, n)
		for _, m := range adj[n] {
			switch color[m] {
			case white:
				if dfs(m) {
					return true
				}
			case gray:
				start := 0
				for k, v := range stack {
					if v == m {
						start = k
						break
					}
				}
				cycle = append(append([]string{}, stack[start:]...), m)
				return true
			}
		}
		stack = stack[:len(stack)-1]
		color[n] = black
		return false
	}
	for i := range stories {
		if color[stories[i].ID] == white && dfs(stories[i].ID) {
			return strings.Join(cycle, " -> ")
		}
		for j := range stories[i].Tasks {
			id := stories[i].Tasks[j].ID
			if color[id] == white && dfs(id) {
				return strings.Join(cycle, " -> ")
			}
		}
	}
	return ""
}

// RepairDependsOn (v8.36.6) re-runs resolveDependsOn against a PRD's
// already-stored stories/tasks. For PRDs whose SetStories call predates the
// v8.36.5 fix, DependsOn entries are still stuck as raw titles and were
// never actually enforced — this repairs an existing PRD in place instead
// of losing all progress via reset_to_draft + a fresh decompose. If an
// entry can no longer be resolved, or the stored plan is cyclic, the error
// is returned and nothing is persisted.
func (s *Store) RepairDependsOn(prdID string) (*PRD, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prd, ok := s.prds[prdID]
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if err := resolveDependsOn(prd.Story, s.stories, s.tasks); err != nil {
		return nil, err
	}
	prd.UpdatedAt = time.Now()
	if err := s.persistPRD(prdID); err != nil {
		return nil, err
	}
	return prd, nil
}

// SaveTask updates one task's state.
func (s *Store) SaveTask(t *Task) error {
	d := s.objectTagDeriver
	var derived []string
	if d != nil {
		// Same discipline as SavePRD: derivation (a fact read that must
		// not run under s.mu) before the lock; the full derived list
		// replaces the stored one — no-op when equal — with the
		// assignment inside the lock, ordered against the persist encode
		// of the PRD's task list.
		derived = d.ObjectTagsForTask(t)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if d != nil {
		t.SystemTags = replaceSystemTags(t.SystemTags, derived)
	}
	t.UpdatedAt = time.Now()
	s.tasks[t.ID] = t
	return s.persistPRD(t.PRDID)
}

// GetTask by ID.
func (s *Store) GetTask(id string) (*Task, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	return t, ok
}

// WithLock runs f holding the store lock. Plain field writes to a PRD,
// Story or Task reachable from the store must go through it so they are
// ordered against persist's JSON encoding and against snapshot reads; f
// must not call other Store methods (the lock is not re-entrant).
func (s *Store) WithLock(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

// TaskSnapshot returns a value copy of one task taken under the store
// lock. Safe for concurrent readers: unlike GetTask's shared pointer,
// whose fields the executor mutates (status/wait transitions) while a
// run is in flight, the returned copy is decoupled from it. Callers
// that inspect task fields while a Manager is running should use this.
func (s *Store) TaskSnapshot(id string) (Task, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return Task{}, false
	}
	return *t, true
}

// MutateTask applies f to one canonical task under the store lock and
// persists the result. Status/wait mutations made this way are
// synchronized with TaskSnapshot reads from other goroutines, unlike
// direct field writes on GetTask's shared pointer (a pattern that is
// race-unsafe the moment a concurrent reader — the API server polls
// task state during runs — is involved).
func (s *Store) MutateTask(id string, f func(*Task)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return false
	}
	f(t)
	t.UpdatedAt = time.Now()
	_ = s.persistPRD(t.PRDID)
	return true
}

// MutatePRD applies f to one canonical PRD under the store lock and persists
// the result only when f returns true (a no-op reports false and leaves the
// stored PRD untouched). Field mutations made this way are synchronized with
// SnapshotPRD reads from other goroutines, unlike direct field writes on
// GetPRD's shared pointer (a pattern that is race-unsafe the moment a
// concurrent reader is involved — e.g. setPRDWaitReason racing a status poll
// during a run). Mirrors MutateTask at the PRD level.
func (s *Store) MutatePRD(id string, f func(p *PRD) bool) bool {
	ok, _ := s.MutatePRDErr(id, f)
	return ok
}

// MutatePRDErr is MutatePRD that also returns the error of the write. The
// change is made in memory whether or not the write succeeds, as with
// MutatePRD; the error is nil when nothing changed.
func (s *Store) MutatePRDErr(id string, f func(p *PRD) bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.prds[id]
	if !ok {
		return false, nil
	}
	before := p.Status
	if !f(p) {
		return false, nil
	}
	p.UpdatedAt = time.Now()
	if s.mutateSaveHook != nil {
		s.mutateSaveHook(p)
	}
	if p.Status != before {
		s.savedStatus[id] = p.Status
	}
	return true, s.persistPRD(id)
}

// reindexPRDLocked rebuilds the s.stories/s.tasks lookup maps for every
// story/task currently in prd.Story. Callers must hold s.mu. Required after
// any append/remove on prd.Story or a nested Tasks slice: Go's append can
// reallocate the backing array, which would silently orphan any pointer
// previously stored in s.stories/s.tasks (SetStories only ever populates
// these once from a freshly-decoded slice, so this reallocation hazard was
// never hit before AddStory/AddTask/RemoveStory/RemoveTask started
// mutating an existing PRD's slices incrementally).
func (s *Store) reindexPRDLocked(prd *PRD) {
	for i := range prd.Story {
		s.stories[prd.Story[i].ID] = &prd.Story[i]
		for j := range prd.Story[i].Tasks {
			s.tasks[prd.Story[i].Tasks[j].ID] = &prd.Story[i].Tasks[j]
		}
	}
}

// AddStory appends a new, empty (no tasks yet) story to a PRD. Operator-
// requested: structural edits (add/remove a story or task) without having
// to re-run decompose and hand the whole structure back to the LLM.
func (s *Store) AddStory(prdID, title, description string) (*Story, error) {
	left := s.idLeftovers()
	s.mu.Lock()
	defer s.mu.Unlock()
	prd, ok := s.prds[prdID]
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	id, err := s.unusedIDLocked(newID, left, nil)
	if err != nil {
		return nil, fmt.Errorf("new story id: %w", err)
	}
	story := Story{
		ID:          id,
		PRDID:       prdID,
		Title:       title,
		Description: description,
		Status:      StoryPending,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}
	prd.Story = append(prd.Story, story)
	prd.UpdatedAt = time.Now()
	s.reindexPRDLocked(prd)
	if err := s.persistPRD(prdID); err != nil {
		return nil, err
	}
	return &prd.Story[len(prd.Story)-1], nil
}

// RemoveStory deletes a story and all of its tasks from a PRD.
func (s *Store) RemoveStory(prdID, storyID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prd, ok := s.prds[prdID]
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	idx := -1
	for i := range prd.Story {
		if prd.Story[i].ID == storyID {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("story %q not found in prd %q", storyID, prdID)
	}
	for _, t := range prd.Story[idx].Tasks {
		delete(s.tasks, t.ID)
	}
	delete(s.stories, storyID)
	prd.Story = append(prd.Story[:idx], prd.Story[idx+1:]...)
	prd.UpdatedAt = time.Now()
	s.reindexPRDLocked(prd)
	return s.persistPRD(prdID)
}

// AddTask appends a new task to an existing story.
func (s *Store) AddTask(prdID, storyID, title, spec string, dependsOn []string) (*Task, error) {
	left := s.idLeftovers()
	s.mu.Lock()
	defer s.mu.Unlock()
	prd, ok := s.prds[prdID]
	if !ok {
		return nil, fmt.Errorf("prd %q not found", prdID)
	}
	if len(dependsOn) > 0 {
		existing := map[string]bool{}
		for _, st := range prd.Story {
			for _, t := range st.Tasks {
				existing[t.ID] = true
			}
		}
		for _, dep := range dependsOn {
			if !existing[dep] {
				return nil, fmt.Errorf("depends_on task %q not found in prd %q", dep, prdID)
			}
		}
	}
	for i := range prd.Story {
		if prd.Story[i].ID != storyID {
			continue
		}
		id, err := s.unusedIDLocked(newID, left, nil)
		if err != nil {
			return nil, fmt.Errorf("new task id: %w", err)
		}
		task := Task{
			ID:        id,
			StoryID:   storyID,
			PRDID:     prdID,
			Title:     title,
			Spec:      spec,
			DependsOn: dependsOn,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}
		prd.Story[i].Tasks = append(prd.Story[i].Tasks, task)
		prd.Story[i].UpdatedAt = time.Now()
		prd.UpdatedAt = time.Now()
		s.reindexPRDLocked(prd)
		if err := s.persistPRD(prdID); err != nil {
			return nil, err
		}
		return &prd.Story[i].Tasks[len(prd.Story[i].Tasks)-1], nil
	}
	return nil, fmt.Errorf("story %q not found in prd %q", storyID, prdID)
}

// RemoveTask deletes one task from a story.
func (s *Store) RemoveTask(prdID, storyID, taskID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prd, ok := s.prds[prdID]
	if !ok {
		return fmt.Errorf("prd %q not found", prdID)
	}
	for i := range prd.Story {
		if prd.Story[i].ID != storyID {
			continue
		}
		idx := -1
		for j := range prd.Story[i].Tasks {
			if prd.Story[i].Tasks[j].ID == taskID {
				idx = j
				break
			}
		}
		if idx == -1 {
			return fmt.Errorf("task %q not found in story %q", taskID, storyID)
		}
		delete(s.tasks, taskID)
		prd.Story[i].Tasks = append(prd.Story[i].Tasks[:idx], prd.Story[i].Tasks[idx+1:]...)
		prd.Story[i].UpdatedAt = time.Now()
		prd.UpdatedAt = time.Now()
		s.reindexPRDLocked(prd)
		return s.persistPRD(prdID)
	}
	return fmt.Errorf("story %q not found in prd %q", storyID, prdID)
}

// maxLearnings (BL292, v5.6.0) — cap on the in-memory + JSONL learnings
// store. BL57 KG learnings get appended on every PRD task completion;
// over a long-lived daemon the slice + the rewrite-everything persist
// pattern blows up. Trim keeps the most-recent N — older learnings are
// already mirrored into episodic memory + the KG so the autonomous
// store doesn't need to be the source of truth.
const maxLearnings = 1000

// AddLearning appends one learning.
func (s *Store) AddLearning(l Learning) error {
	if l.ID == "" {
		id, err := s.unusedID(newID)
		if err != nil {
			return fmt.Errorf("new learning id: %w", err)
		}
		l.ID = id
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if l.CreatedAt.IsZero() {
		l.CreatedAt = time.Now()
	}
	s.learnings = append(s.learnings, l)
	if len(s.learnings) > maxLearnings {
		s.learnings = s.learnings[len(s.learnings)-maxLearnings:]
	}
	return s.persistOthers()
}

// ListLearnings returns all stored learnings.
func (s *Store) ListLearnings() []Learning {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Learning, len(s.learnings))
	copy(out, s.learnings)
	return out
}

// load reads JSONL files into memory. Missing files are not errors.
// SaveGuardrailProfile upserts a profile (BL303 S2).
func (s *Store) SaveGuardrailProfile(p *GuardrailProfile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.profiles[p.ID] = p
	return s.persistOthers()
}

// GetGuardrailProfile returns a profile by ID (BL303 S2).
func (s *Store) GetGuardrailProfile(id string) (*GuardrailProfile, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.profiles[id]
	return p, ok
}

// ListGuardrailProfiles returns all profiles newest-first (BL303 S2).
func (s *Store) ListGuardrailProfiles() []*GuardrailProfile {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*GuardrailProfile, 0, len(s.profiles))
	for _, p := range s.profiles {
		out = append(out, p)
	}
	// Sort newest-first.
	for i := 0; i < len(out)-1; i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].CreatedAt.After(out[i].CreatedAt) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// DeleteGuardrailProfile removes a profile by ID (BL303 S2).
func (s *Store) DeleteGuardrailProfile(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.profiles[id]; !ok {
		return fmt.Errorf("guardrail profile %q not found", id)
	}
	delete(s.profiles, id)
	return s.persistOthers()
}

// SaveTag upserts a tag.
func (s *Store) SaveTag(t *Tag) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tags[t.ID] = t
	return s.persistOthers()
}

// GetTag returns a tag by ID.
func (s *Store) GetTag(id string) (*Tag, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tags[id]
	return t, ok
}

// ListTags returns all tags sorted by name (ID as tiebreak).
func (s *Store) ListTags() []*Tag {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Tag, 0, len(s.tags))
	for _, t := range s.tags {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// DeleteTag removes a tag by ID.
func (s *Store) DeleteTag(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tags[id]; !ok {
		return fmt.Errorf("tag %q not found", id)
	}
	delete(s.tags, id)
	return s.persistOthers()
}

// SaveRetryProfile upserts a profile (BL410 Phase 1).
func (s *Store) SaveRetryProfile(p *RetryProfile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retryProfiles[p.ID] = p
	return s.persistOthers()
}

// GetRetryProfile returns a profile by ID (BL410 Phase 1).
func (s *Store) GetRetryProfile(id string) (*RetryProfile, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.retryProfiles[id]
	return p, ok
}

// ListRetryProfiles returns all profiles newest-first (BL410 Phase 1).
func (s *Store) ListRetryProfiles() []*RetryProfile {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*RetryProfile, 0, len(s.retryProfiles))
	for _, p := range s.retryProfiles {
		out = append(out, p)
	}
	for i := 0; i < len(out)-1; i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].CreatedAt.After(out[i].CreatedAt) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// DeleteRetryProfile removes a profile by ID (BL410 Phase 1).
func (s *Store) DeleteRetryProfile(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.retryProfiles[id]; !ok {
		return fmt.Errorf("retry profile %q not found", id)
	}
	delete(s.retryProfiles, id)
	return s.persistOthers()
}

func (s *Store) load() error {
	if err := s.loadPRDs(); err != nil {
		return err
	}
	s.rebuildSummaryLocked() // index every loaded Automaton
	s.clearStaleProgress()   // boot-time safety re-check of the progress invariant
	if err := loadJSONL(filepath.Join(s.dir, "learnings.jsonl"), func(line []byte) error {
		var l Learning
		if err := json.Unmarshal(line, &l); err != nil {
			return err
		}
		s.learnings = append(s.learnings, l)
		return nil
	}); err != nil {
		return err
	}
	if err := loadJSONL(filepath.Join(s.dir, "guardrail_profiles.jsonl"), func(line []byte) error {
		var p GuardrailProfile
		if err := json.Unmarshal(line, &p); err != nil {
			return err
		}
		s.profiles[p.ID] = &p
		return nil
	}); err != nil {
		return err
	}
	if err := loadJSONL(filepath.Join(s.dir, "tags.jsonl"), func(line []byte) error {
		var t Tag
		if err := json.Unmarshal(line, &t); err != nil {
			return err
		}
		s.tags[t.ID] = &t
		return nil
	}); err != nil {
		return err
	}
	if err := loadJSONL(filepath.Join(s.dir, "retry_profiles.jsonl"), func(line []byte) error {
		var p RetryProfile
		if err := json.Unmarshal(line, &p); err != nil {
			return err
		}
		s.retryProfiles[p.ID] = &p
		return nil
	}); err != nil {
		return err
	}
	return nil
}

// clearStaleProgress enforces the task-progress invariant at persist time:
// Progress and LoopingWarning are only ever meaningful while the task is in
// progress (in_progress or verifying — the two states the worker can be
// actively running in). Any terminal or waiting task must carry neither,
// and centralizing the check here means it holds no matter which save path
// ran — SavePRD, SaveTask, MutateTask, the executor's terminal transitions,
// the coordinator's auto-fail, resets, cancels — instead of every caller
// having to remember to clear the field.
//
// Callers must hold s.mu. The mutation is deliberate and happens before the
// serialize step, so both the on-disk JSONL and the shared in-memory task
// pointer (which GetPRD/BuildTasksView read straight off) end up clean.
func (s *Store) clearStaleProgress() {
	for _, t := range s.tasks {
		clearTaskStaleProgress(t)
	}
}

// clearTaskStaleProgress applies the same invariant to one task.
func clearTaskStaleProgress(t *Task) {
	if t == nil || progressActive(t.Status) {
		return
	}
	if t.Progress != nil || t.LoopingWarning != "" {
		t.ClearProgress()
	}
}

// clearStaleProgressForPRD applies the invariant to the tasks of one PRD
// (the per-record persist path writes one PRD at a time, so the whole-store
// sweep is not needed on every save). An unknown id falls back to the
// whole-store sweep.
func (s *Store) clearStaleProgressForPRD(id string) {
	p, ok := s.prds[id]
	if !ok {
		s.clearStaleProgress()
		return
	}
	for i := range p.Story {
		for j := range p.Story[i].Tasks {
			clearTaskStaleProgress(&p.Story[i].Tasks[j])
		}
	}
}

// persistOthers rewrites the learnings, guardrail profile, tag and retry
// profile files. PRDs are written one record at a time by persistPRD and
// are not touched here.
func (s *Store) persistOthers() error {
	if err := writeJSONL(filepath.Join(s.dir, "learnings.jsonl"), len(s.learnings), func(emit func(any) error) error {
		for _, l := range s.learnings {
			if err := emit(l); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := writeJSONL(filepath.Join(s.dir, "guardrail_profiles.jsonl"), len(s.profiles), func(emit func(any) error) error {
		for _, p := range s.profiles {
			if err := emit(p); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := writeJSONL(filepath.Join(s.dir, "tags.jsonl"), len(s.tags), func(emit func(any) error) error {
		for _, t := range s.tags {
			if err := emit(t); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return writeJSONL(filepath.Join(s.dir, "retry_profiles.jsonl"), len(s.retryProfiles), func(emit func(any) error) error {
		for _, p := range s.retryProfiles {
			if err := emit(p); err != nil {
				return err
			}
		}
		return nil
	})
}

func loadJSONL(path string, on func([]byte) error) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if err := on([]byte(line)); err != nil {
			return err
		}
	}
	return nil
}

func writeJSONL(path string, _ int, fn func(emit func(any) error) error) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck
	enc := json.NewEncoder(f)
	return fn(func(v any) error { return enc.Encode(v) })
}

// newID returns an 8-hex string (store.go IDs throughout the package are
// documented as "8-hex").
//
// The high half is the low 16 bits of a 65.536 µs clock window and the low half
// counts the ids drawn within one window. The id therefore repeats every 2^32
// ns (about 4.29 s) and is NOT a unique or ordered value on its own: a caller
// that stores it must draw it through unusedIDLocked / drawUnusedID, which
// checks the store and leftover work (see id_alloc.go for the collision odds).
// newID itself never returns the same value twice within one process.
//
// Ids drawn close together increase, which the executor's ID-sort fallback
// (executor.go topoSort) relies on; that does not hold across a 4.29 s cycle.
var (
	idMu         sync.Mutex
	idLastBucket uint32
	idCounter    uint32
	// idClock is the clock newID reads; tests replace it to force a repeat.
	idClock = time.Now
	// idIssued is every id newID has handed out in this process.
	idIssued = map[string]bool{}
)

func newID() string {
	idMu.Lock()
	defer idMu.Unlock()
	for {
		if id := nextIDLocked(); !idIssued[id] {
			idIssued[id] = true
			return id
		}
	}
}

// nextIDLocked is one draw of the generator. Callers hold idMu.
func nextIDLocked() string {
	bucket := uint32(idClock().UnixNano() >> 16) // ns since epoch, in windows of 65536 ns
	if bucket > idLastBucket {
		idLastBucket = bucket
		idCounter = 1
	} else {
		// First call, or clock did not advance past the last window, or the
		// clock stepped backwards: keep the monotonic sequence going instead
		// of issuing a smaller id.
		idCounter++
		if idCounter >= 1<<16 { // sustained >1M ids/s: carry into next window, don't collide
			idCounter = 1
			idLastBucket++
			if bucket > idLastBucket {
				idLastBucket = bucket
				idCounter = 1
			}
		}
	}
	return fmt.Sprintf("%08x", (idLastBucket<<16)|idCounter)
}
