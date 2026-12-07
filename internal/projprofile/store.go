package projprofile

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/planrecords"
)

// State is where a project's profile stands.
type State = planrecords.State

// The states. A project with no record is StateNone, which is never stored.
const (
	StateNone     State = "none"
	StateProposed       = planrecords.StateProposed
	StateApproved       = planrecords.StateApproved
	StateChanged        = planrecords.StateChanged
)

var (
	// ErrNoProfile means the project has no profile record.
	ErrNoProfile = errors.New("project profile: the project has no profile")
	// ErrStaleVersion means the version named is not the current one.
	ErrStaleVersion = errors.New("project profile: that version is not the current one")
)

// Approval is what was approved, by whom and when.
type Approval struct {
	Version int     `json:"version"`
	By      string  `json:"by"`
	At      string  `json:"at"`
	Hash    string  `json:"hash"`
	Content Profile `json:"content"`
}

// Record is one project's profile: the current version and the last approved one.
type Record struct {
	Project  string    `json:"project"`
	State    State     `json:"state"`
	Version  int       `json:"version"`
	Content  Profile   `json:"content"`
	Approved *Approval `json:"approved,omitempty"`
}

type body struct {
	Version  int       `json:"version"`
	Content  Profile   `json:"content"`
	Approved *Approval `json:"approved,omitempty"`
}

// Store keeps the profiles in the plan record store, sealed and audited there.
type Store struct {
	records *planrecords.Store
	// mu keeps a write from landing between another write's read and save.
	mu sync.Mutex
}

// NewStore returns the profile store over the plan record store.
func NewStore(records *planrecords.Store) *Store { return &Store{records: records} }

// Get returns the project's profile; with no record its state is StateNone.
func (s *Store) Get(project string) (Record, error) {
	rec, ok := s.records.Profile(project)
	if !ok {
		return Record{Project: project, State: StateNone}, nil
	}
	var b body
	if err := json.Unmarshal([]byte(rec.Body), &b); err != nil {
		return Record{}, fmt.Errorf("project profile: record of %s cannot be read: %w", project, err)
	}
	return Record{Project: project, State: rec.State, Version: b.Version, Content: b.Content, Approved: b.Approved}, nil
}

// Propose makes content the current version, to be approved. Content equal to
// the current version changes nothing.
func (s *Store) Propose(project string, content Profile, actor string) (Record, error) {
	if err := content.Validate(); err != nil {
		return Record{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.Get(project)
	if err != nil {
		return Record{}, err
	}
	if cur.State != StateNone && cur.Content.Hash() == content.Hash() {
		return cur, nil
	}
	cur.State, cur.Content = StateProposed, content
	cur.Version++
	return s.save(cur, actor)
}

// Approve approves the named version, which must be the current one.
func (s *Store) Approve(project string, version int, by string) (Record, error) {
	if strings.TrimSpace(by) == "" {
		return Record{}, errors.New("project profile: an approval names who approved")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.Get(project)
	switch {
	case err != nil:
		return Record{}, err
	case cur.State == StateNone:
		return Record{}, ErrNoProfile
	case version != cur.Version:
		return Record{}, ErrStaleVersion
	case cur.State == StateApproved:
		return cur, nil
	}
	cur.State = StateApproved
	cur.Approved = &Approval{Version: version, By: by, At: time.Now().UTC().Format(time.RFC3339),
		Hash: cur.Content.Hash(), Content: cur.Content}
	return s.save(cur, by)
}

// MarkChanged marks an approved profile whose source files moved on. The
// values stay as approved; a profile in any other state is left alone.
func (s *Store) MarkChanged(project, actor string) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.Get(project)
	switch {
	case err != nil:
		return Record{}, err
	case cur.State == StateNone:
		return Record{}, ErrNoProfile
	case cur.State != StateApproved:
		return cur, nil
	}
	cur.State = StateChanged
	return s.save(cur, actor)
}

func (s *Store) save(r Record, actor string) (Record, error) {
	raw, err := json.Marshal(body{Version: r.Version, Content: r.Content, Approved: r.Approved})
	if err != nil {
		return Record{}, err
	}
	if _, err := s.records.SaveProfile(r.Project, r.State, string(raw), actor); err != nil {
		return Record{}, err
	}
	return s.Get(r.Project)
}
