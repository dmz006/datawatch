// Package inboundq keeps accepted inbound items on disk until their consumer
// has taken them, so a restart between the "accepted" answer and the handling
// does not lose them.
package inboundq

import (
	"encoding/json"
	"errors"
	"fmt"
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
	ID      string          `json:"id"`
	Data    json.RawMessage `json:"data"`
	Started bool            `json:"started,omitempty"`
	Paused  string          `json:"paused,omitempty"`
}

type state struct {
	Pending []Item   `json:"pending"`
	Paused  []Item   `json:"paused,omitempty"`
	Handled []string `json:"handled"`
}

type Queue struct {
	mu         sync.Mutex
	path       string
	key        []byte
	maxPending int
	st         state
	alert      func(title, body string)
	notices    [][2]string
}

// Open loads path, or starts empty when it does not exist. key encrypts the
// file the same way the other stores do; nil keeps it plain. A file that cannot
// be read is renamed to path+".unreadable", untouched, and the queue starts empty.
func Open(path string, key []byte, maxPending int) (*Queue, error) {
	if maxPending < 1 {
		maxPending = DefaultMaxPending
	}
	q := &Queue{path: path, key: key, maxPending: maxPending}
	raw, err := secfile.ReadFile(path, key)
	if errors.Is(err, os.ErrNotExist) {
		return q, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &q.st)
	}
	if err != nil {
		q.st = state{}
		aside := path + ".unreadable"
		if renameErr := os.Rename(path, aside); renameErr != nil {
			return nil, err
		}
		q.notices = append(q.notices, [2]string{"Saved inbound items could not be read",
			fmt.Sprintf("%s could not be read (%v). It was kept as %s and the queue started empty.", path, err, aside)})
	}
	return q, nil
}

// SetAlert sets where notices go and sends any that arose while opening.
func (q *Queue) SetAlert(fn func(title, body string)) {
	q.mu.Lock()
	q.alert = fn
	notices := q.notices
	q.notices = nil
	q.mu.Unlock()
	for _, n := range notices {
		fn(n[0], n[1])
	}
}

func (q *Queue) raise(title, body string) {
	if q.alert != nil {
		q.alert(title, body)
		return
	}
	q.notices = append(q.notices, [2]string{title, body})
}

// Seen reports whether id is saved and waiting, or was already handled.
func (q *Queue) Seen(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.seenLocked(id)
}

func (q *Queue) seenLocked(id string) bool {
	for _, list := range [][]Item{q.st.Pending, q.st.Paused} {
		for _, it := range list {
			if it.ID == id {
				return true
			}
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
	if len(q.st.Pending)+len(q.st.Paused) >= q.maxPending {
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
	next.Paused = q.st.Paused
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

// Start records that id is about to run. After a restart a started item that
// is not Done is paused instead of run again.
func (q *Queue) Start(id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	next := q.st
	next.Pending = append([]Item(nil), q.st.Pending...)
	for i := range next.Pending {
		if next.Pending[i].ID == id {
			next.Pending[i].Started = true
			if err := q.saveLocked(next); err != nil {
				return err
			}
			q.st = next
			return nil
		}
	}
	return nil
}

// Recover is called once after a restart. Started items that were never marked
// handled move to the paused list and raise an alert; the never-started items
// are returned to run.
func (q *Queue) Recover() []Item {
	q.mu.Lock()
	defer q.mu.Unlock()
	next := q.st
	next.Pending = nil
	next.Paused = append([]Item(nil), q.st.Paused...)
	var run []Item
	var moved []Item
	for _, it := range q.st.Pending {
		if !it.Started {
			next.Pending = append(next.Pending, it)
			run = append(run, it)
			continue
		}
		it.Paused = "it was running when the daemon stopped and running it again could repeat an action"
		next.Paused = append(next.Paused, it)
		moved = append(moved, it)
	}
	if len(moved) == 0 {
		return run
	}
	if err := q.saveLocked(next); err != nil {
		return nil
	}
	q.st = next
	for _, it := range moved {
		q.raise("Saved inbound item paused", fmt.Sprintf("Item %s in %s is paused: %s.", it.ID, q.path, it.Paused))
	}
	return run
}

// SetAside moves a pending item that cannot be read to the paused list, with
// its data untouched, and raises an alert.
func (q *Queue) SetAside(id, reason string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	next := q.st
	next.Pending = nil
	next.Paused = append([]Item(nil), q.st.Paused...)
	var moved *Item
	for _, it := range q.st.Pending {
		if it.ID == id {
			it.Paused = reason
			next.Paused = append(next.Paused, it)
			moved = &it
			continue
		}
		next.Pending = append(next.Pending, it)
	}
	if moved == nil {
		return nil
	}
	if err := q.saveLocked(next); err != nil {
		return err
	}
	q.st = next
	q.raise("Saved inbound item set aside", fmt.Sprintf("Item %s in %s is set aside: %s.", id, q.path, reason))
	return nil
}

// Paused returns the items set aside with their reasons.
func (q *Queue) Paused() []Item {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]Item(nil), q.st.Paused...)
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
