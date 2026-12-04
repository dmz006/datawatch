package autonomous

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Same shape as delivery.CheckScopeID; delivery imports this package, so it cannot be called here.
var wakeCodeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

var ErrWakeEntryUnreadable = errors.New("unreadable wake journal entry")

// IDs and codes only, never words from people or models: the journal is readable on disk.
type WakeEntry struct {
	EventID      string    `json:"event_id"`
	Kind         string    `json:"kind"`
	AutomatonID  string    `json:"automaton_id,omitempty"`
	TaskID       string    `json:"task_id,omitempty"`
	AutomationID string    `json:"automation_id,omitempty"`
	NewStatus    string    `json:"new_status,omitempty"`
	At           time.Time `json:"at"`
}

type WakeJournal struct {
	dir  string
	torn map[string]bool

	mu      sync.Mutex
	lastErr error
}

func OpenWakeJournal(dir string) (*WakeJournal, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("wake journal: %w", err)
	}
	if err := syncWakeFolder(filepath.Dir(dir)); err != nil {
		return nil, fmt.Errorf("wake journal: %w", err)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("wake journal: %w", err)
	}
	// A temp file found at open was cut off mid-save; later ones belong to an Append still running.
	torn := map[string]bool{}
	for _, f := range files {
		if strings.HasPrefix(f.Name(), ".tmp-") {
			torn[f.Name()] = true
		}
	}
	return &WakeJournal{dir: dir, torn: torn}, nil
}

// Append runs inside emit, whose caller may hold m.mu: it must take no Manager or store lock.
func (j *WakeJournal) Append(e WakeEntry) error {
	err := j.save(e)
	if err != nil {
		j.mu.Lock()
		j.lastErr = err
		j.mu.Unlock()
	}
	return err
}

// A later successful Append does not clear it: the wake that failed is still not recorded.
func (j *WakeJournal) LastError() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.lastErr
}

func (j *WakeJournal) save(e WakeEntry) error {
	path, err := j.path(e.EventID)
	if err != nil {
		return err
	}
	if !wakeCodeRe.MatchString(e.NewStatus) {
		e.NewStatus = ""
	}
	data, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("wake journal: encode %s: %w", e.EventID, err)
	}
	if err := atomicWriteFile(path, data); err != nil {
		return fmt.Errorf("wake journal: save %s: %w", e.EventID, err)
	}
	if err := syncWakeFolder(j.dir); err != nil {
		return fmt.Errorf("wake journal: save %s: %w", e.EventID, err)
	}
	return nil
}

// Pending returns the saved wakes, oldest first. A non-nil error means some may be
// missing from the list, so an empty list with an error is not "nothing waiting".
func (j *WakeJournal) Pending() ([]WakeEntry, error) {
	files, err := os.ReadDir(j.dir)
	if err != nil {
		return nil, fmt.Errorf("wake journal: list: %w", err)
	}
	var entries []WakeEntry
	var bad []error
	for _, f := range files {
		name := f.Name()
		if j.torn[name] {
			bad = append(bad, fmt.Errorf("wake journal: %s: %w", name, ErrWakeEntryUnreadable))
			continue
		}
		if filepath.Ext(name) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(j.dir, name)) // #nosec G304 -- a name listed in the journal folder
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		var e WakeEntry
		if err == nil {
			err = json.Unmarshal(data, &e)
		}
		if err == nil && e.EventID+".json" != name {
			err = errors.New("the event ID does not match the file name")
		}
		if err != nil {
			bad = append(bad, fmt.Errorf("wake journal: %s: %w: %w", name, ErrWakeEntryUnreadable, err))
			continue
		}
		entries = append(entries, e)
	}
	slices.SortStableFunc(entries, func(a, b WakeEntry) int { return a.At.Compare(b.At) })
	return entries, errors.Join(bad...)
}

func (j *WakeJournal) Done(id string) error {
	path, err := j.path(id)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("wake journal: done %s: %w", id, err)
	}
	if err := syncWakeFolder(j.dir); err != nil {
		return fmt.Errorf("wake journal: done %s: %w", id, err)
	}
	return nil
}

func (j *WakeJournal) path(id string) (string, error) {
	if !wakeCodeRe.MatchString(id) {
		return "", errors.New("wake journal: the event ID is not a plain code")
	}
	return filepath.Join(j.dir, id+".json"), nil
}

func syncWakeFolder(dir string) error {
	// Windows cannot flush a folder handle.
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir) // #nosec G304 -- the journal folder or its parent
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}

type wakeHook struct {
	journal *WakeJournal
	wanted  func(kind string) bool
}

// wanted runs inside emit, whose caller may hold m.mu: it must take no Manager or store lock.
func (m *Manager) SetWakeJournal(j *WakeJournal, wanted func(kind string) bool) {
	d := m.lifecycleBus()
	if j == nil || wanted == nil {
		d.wake.Store(nil)
		return
	}
	d.wake.Store(&wakeHook{journal: j, wanted: wanted})
}

func (d *lifecycleDispatcher) journalWake(ev LifecycleEvent) {
	h := d.wake.Load()
	if h == nil || !h.wanted(ev.Kind) {
		return
	}
	// A failed save never stops the event; the journal keeps the error.
	_ = h.journal.Append(WakeEntry{
		EventID: ev.ID, Kind: ev.Kind, AutomatonID: ev.PRDID, TaskID: ev.TaskID,
		AutomationID: ev.AutomationID, NewStatus: ev.NewStatus, At: ev.At,
	})
}
