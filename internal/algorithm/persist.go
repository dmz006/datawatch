// The tracker's state file: Algorithm Mode runs carry on after a daemon
// restart.

package algorithm

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"sort"

	"github.com/dmz006/datawatch/internal/secfile"
)

// NewPersistentTracker returns a Tracker that loads its state from path and
// saves every change there, sealed when key is non-nil. The Tracker is always
// usable. When an existing file cannot be read or decoded the error says so,
// and the file is left as it is: nothing is saved by that Tracker.
func NewPersistentTracker(path string, key []byte) (*Tracker, error) {
	t := NewTracker()
	data, err := secfile.ReadFile(path, key)
	if errors.Is(err, fs.ErrNotExist) {
		t.path, t.key = path, key
		return t, nil
	}
	var saved []*State
	if err == nil {
		err = json.Unmarshal(data, &saved)
	}
	if err != nil {
		return t, fmt.Errorf("algorithm state %s not loaded; the file is kept and changes are not saved: %w", path, err)
	}
	for _, s := range saved {
		if s != nil && s.SessionID != "" {
			t.state[s.SessionID] = s
		}
	}
	t.path, t.key = path, key
	return t, nil
}

// saveLocked writes every state to the state file. The caller holds t.mu.
func (t *Tracker) saveLocked() {
	if t.path == "" {
		return
	}
	all := make([]*State, 0, len(t.state))
	for _, s := range t.state {
		all = append(all, s)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].SessionID < all[j].SessionID })
	data, err := json.Marshal(all)
	if err == nil {
		err = secfile.WriteFile(t.path, data, 0600, t.key)
	}
	if err != nil {
		log.Printf("[warn] algorithm state not saved; a daemon restart will not keep this change: %v", err)
	}
}
