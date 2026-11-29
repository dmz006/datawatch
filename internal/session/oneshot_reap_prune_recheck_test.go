package session

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// Deleting a folder takes time, and a session later in the same pass can be
// restarted meanwhile. Its folder is in use again and must be kept.
func TestPruneSessionFoldersKeepsFolderRestartedDuringPass(t *testing.T) {
	m := newTestManager(t)
	m.dataDir = t.TempDir()
	long := time.Now().Add(-365 * 24 * time.Hour)
	folder := func(id string) string { return filepath.Join(m.dataDir, "sessions", id) }
	sessions := map[string]*Session{}
	for _, id := range []string{"h-aa01", "h-bb02", "h-cc03", "h-dd04"} {
		s := &Session{ID: id[2:], FullID: id, State: StateComplete, UpdatedAt: long}
		if err := m.store.Save(s); err != nil {
			t.Fatalf("save: %v", err)
		}
		if err := os.MkdirAll(folder(id), 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		sessions[id] = s
	}
	m.pruneRemoveAll = func(dir string) error {
		if dir == folder("h-aa01") {
			m.store.Mutate(func() {
				// Restarted and still running.
				sessions["h-bb02"].State = StateRunning
				sessions["h-bb02"].UpdatedAt = time.Now()
				// Restarted and already finished again.
				sessions["h-cc03"].UpdatedAt = time.Now()
			})
		}
		return os.RemoveAll(dir)
	}

	removed := m.PruneSessionFolders(time.Now())

	if want := []string{"h-aa01", "h-dd04"}; !reflect.DeepEqual(removed, want) {
		t.Errorf("removed = %v, want %v", removed, want)
	}
	for _, id := range []string{"h-bb02", "h-cc03"} {
		if _, err := os.Stat(folder(id)); err != nil {
			t.Errorf("folder of %s, restarted during the pass, is gone: %v", id, err)
		}
	}
}
