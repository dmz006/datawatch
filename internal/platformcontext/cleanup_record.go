package platformcontext

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/dmz006/datawatch/internal/secfile"
)

// The outcomes that finish a rules file for a one-time cleanup.
const (
	CleanupRemoved = "blocks_removed"
	CleanupNothing = "nothing_to_remove"
	CleanupUnsafe  = "left_unsafe"
)

type cleanupEntry struct {
	Outcome string    `json:"outcome"`
	At      time.Time `json:"at"`
}

// CleanupRecord is the list of rules files a one-time cleanup has finished with.
type CleanupRecord struct {
	path string
	key  []byte
	done map[string]cleanupEntry
}

// LoadCleanupRecord reads the record at path; a missing file is an empty record.
// A nil key stores it in the clear.
func LoadCleanupRecord(path string, key []byte) (*CleanupRecord, error) {
	r := &CleanupRecord{path: path, key: key, done: map[string]cleanupEntry{}}
	data, err := secfile.ReadFile(path, key)
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &r.done)
	}
	if err != nil {
		return nil, fmt.Errorf("read cleanup record %s: %w", path, err)
	}
	if r.done == nil {
		r.done = map[string]cleanupEntry{}
	}
	return r, nil
}

// Finished reports whether the cleanup is done with the rules file at path.
func (r *CleanupRecord) Finished(path string) bool {
	_, ok := r.done[path]
	return ok
}

// Finish records path with its outcome and saves the record. A path that could
// not be saved is not treated as finished, so it is tried again.
func (r *CleanupRecord) Finish(path, outcome string) error {
	next := make(map[string]cleanupEntry, len(r.done)+1)
	for p, e := range r.done {
		next[p] = e
	}
	next[path] = cleanupEntry{Outcome: outcome, At: time.Now().UTC()}
	data, err := json.MarshalIndent(next, "", "  ")
	if err == nil {
		err = secfile.WriteFile(r.path, data, 0o600, r.key)
	}
	if err != nil {
		return fmt.Errorf("save cleanup record %s: %w", r.path, err)
	}
	r.done = next
	return nil
}
