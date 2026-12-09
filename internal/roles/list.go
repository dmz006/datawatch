package roles

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/dmz006/datawatch/internal/secfile"
)

// InUseReader says what holds a role; each string is plain words for one holder.
type InUseReader interface {
	HoldersOf(role string) []string
}

// List is the one list of roles: the built-ins plus the operator's own,
// saved as one JSON file.
type List struct {
	mu      sync.Mutex
	hold    sync.RWMutex
	path    string
	key     []byte
	own     map[string]Role
	readers []InUseReader
}

// New opens the list at path, creating the folder; key encrypts the file when not nil.
func New(path string, key []byte) (*List, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("role list: mkdir: %w", err)
	}
	l := &List{path: path, key: key, own: map[string]Role{}}
	b, err := secfile.ReadFile(path, key)
	if err != nil {
		if os.IsNotExist(err) {
			return l, nil
		}
		return nil, fmt.Errorf("role list: read: %w", err)
	}
	if len(b) == 0 {
		return l, nil
	}
	var stored []Role
	if err := json.Unmarshal(b, &stored); err != nil {
		return nil, fmt.Errorf("role list: parse: %w", err)
	}
	for _, r := range stored {
		if err := validateName(r.Name); err != nil {
			return nil, fmt.Errorf("role list: stored role: %w", err)
		}
		r.BuiltIn = false
		l.own[r.Name] = r
	}
	return l, nil
}

// All returns the built-in roles, then the operator's, sorted by name.
func (l *List) All() []Role {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append(builtIns(), l.ownSortedLocked()...)
}

func (l *List) ownSortedLocked() []Role {
	out := make([]Role, 0, len(l.own))
	for _, r := range l.own {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Get returns the role with the given name.
func (l *List) Get(name string) (Role, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.getLocked(name)
}

func (l *List) getLocked(name string) (Role, bool) {
	if isBuiltIn(name) {
		return Role{ID: "builtin-" + name, Name: name, Base: name, BuiltIn: true}, true
	}
	r, ok := l.own[name]
	return r, ok
}

// Add makes an operator role based on a built-in role.
func (l *List) Add(name, description, base string) (Role, error) {
	if err := validateName(name); err != nil {
		return Role{}, err
	}
	if err := validateBase(base); err != nil {
		return Role{}, err
	}
	id, err := newID()
	if err != nil {
		return Role{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, dup := l.own[name]; dup {
		return Role{}, fmt.Errorf("role %q already exists", name)
	}
	r := Role{ID: id, Name: name, Description: description, Base: base}
	l.own[name] = r
	if err := l.persistLocked(); err != nil {
		delete(l.own, name)
		return Role{}, err
	}
	return r, nil
}

// Edit changes the description and base of an operator role.
func (l *List) Edit(name, description, base string) (Role, error) {
	if isBuiltIn(name) {
		return Role{}, fmt.Errorf("role %q is built in and cannot be edited", name)
	}
	if err := validateBase(base); err != nil {
		return Role{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	prev, ok := l.own[name]
	if !ok {
		return Role{}, fmt.Errorf("role %q does not exist", name)
	}
	next := prev
	next.Description, next.Base = description, base
	l.own[name] = next
	if err := l.persistLocked(); err != nil {
		l.own[name] = prev
		return Role{}, err
	}
	return next, nil
}

// AddInUseReader registers a reader that Delete asks before it removes a role.
func (l *List) AddInUseReader(r InUseReader) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.readers = append(l.readers, r)
}

// Delete removes an operator role unless a reader says something holds it.
// It waits for every outstanding Hold to be released first.
func (l *List) Delete(name string) error {
	if isBuiltIn(name) {
		return fmt.Errorf("role %q is built in and cannot be deleted", name)
	}
	l.hold.Lock()
	defer l.hold.Unlock()
	l.mu.Lock()
	defer l.mu.Unlock()
	prev, ok := l.own[name]
	if !ok {
		return fmt.Errorf("role %q does not exist", name)
	}
	// Readers run with the list locked, so they must not call back into it.
	var holders []string
	for _, rd := range l.readers {
		holders = append(holders, rd.HoldersOf(name)...)
	}
	if len(holders) > 0 {
		return fmt.Errorf("role %q is in use and cannot be deleted: %s", name, strings.Join(holders, "; "))
	}
	delete(l.own, name)
	if err := l.persistLocked(); err != nil {
		l.own[name] = prev
		return err
	}
	return nil
}

// Hold takes a shared lock on the list so the role cannot be deleted until
// release is called. It fails when the role does not exist.
func (l *List) Hold(name string) (release func(), err error) {
	l.hold.RLock()
	l.mu.Lock()
	_, ok := l.getLocked(name)
	l.mu.Unlock()
	if !ok {
		l.hold.RUnlock()
		return nil, fmt.Errorf("role %q does not exist", name)
	}
	var once sync.Once
	return func() { once.Do(l.hold.RUnlock) }, nil
}

func (l *List) persistLocked() error {
	data, err := json.MarshalIndent(l.ownSortedLocked(), "", "  ")
	if err != nil {
		return fmt.Errorf("role list: marshal: %w", err)
	}
	return secfile.WriteFile(l.path, data, 0o600, l.key)
}
