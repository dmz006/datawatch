// Package inboundq keeps accepted inbound items on disk until their consumer
// has taken them, so a restart between the "accepted" answer and the handling
// does not lose them.
package inboundq

import (
	"encoding/json"
	"errors"
	"os"
	"sync"

	"github.com/dmz006/datawatch/internal/secfile"
)

const (
	DefaultMaxPending = 256
	maxHandledIDs     = 1024
)

var ErrFull = errors.New("inbound queue is full")

type Item struct {
	ID   string          `json:"id"`
	Data json.RawMessage `json:"data"`
}

type state struct {
	Pending []Item   `json:"pending"`
	Handled []string `json:"handled"`
}

type Queue struct {
	mu         sync.Mutex
	path       string
	key        []byte
	maxPending int
	st         state
}

// Open loads path, or starts empty when it does not exist. key encrypts the
// file the same way the other stores do; nil keeps it plain.
func Open(path string, key []byte, maxPending int) (*Queue, error) {
	if maxPending < 1 {
		maxPending = DefaultMaxPending
	}
	q := &Queue{path: path, key: key, maxPending: maxPending}
	raw, err := secfile.ReadFile(path, key)
	if errors.Is(err, os.ErrNotExist) {
		return q, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &q.st); err != nil {
		return nil, err
	}
	return q, nil
}

// Seen reports whether id is saved and waiting, or was already handled.
func (q *Queue) Seen(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.seenLocked(id)
}

func (q *Queue) seenLocked(id string) bool {
	for _, it := range q.st.Pending {
		if it.ID == id {
			return true
		}
	}
	for _, h := range q.st.Handled {
		if h == id {
			return true
		}
	}
	return false
}

// Add saves the item. It returns ErrFull at the bound and any write error, and
// in both cases the item is not saved. An id already seen is a no-op that
// returns duplicate=true.
func (q *Queue) Add(id string, data []byte) (duplicate bool, err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.seenLocked(id) {
		return true, nil
	}
	if len(q.st.Pending) >= q.maxPending {
		return false, ErrFull
	}
	next := q.st
	next.Pending = append(append([]Item(nil), q.st.Pending...), Item{ID: id, Data: data})
	if err := q.saveLocked(next); err != nil {
		return false, err
	}
	q.st = next
	return false, nil
}

// Done marks id handled: it leaves the pending list and its id is remembered.
func (q *Queue) Done(id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	next := state{Handled: append([]string(nil), q.st.Handled...)}
	found := false
	for _, it := range q.st.Pending {
		if it.ID == id {
			found = true
			continue
		}
		next.Pending = append(next.Pending, it)
	}
	if !found {
		return nil
	}
	next.Handled = append(next.Handled, id)
	if len(next.Handled) > maxHandledIDs {
		next.Handled = next.Handled[len(next.Handled)-maxHandledIDs:]
	}
	if err := q.saveLocked(next); err != nil {
		return err
	}
	q.st = next
	return nil
}

// Pending returns the saved items not yet marked handled, oldest first.
func (q *Queue) Pending() []Item {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]Item(nil), q.st.Pending...)
}

func (q *Queue) saveLocked(s state) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return secfile.WriteFile(q.path, raw, 0o600, q.key)
}
