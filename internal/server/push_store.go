// The push registration file: mobile push endpoints carry on after a daemon
// restart. It holds bearer tokens and web-push keys, so it is written only
// through secfile (sealed when encryption is on, mode 0600) and its content
// is never logged or put in an error.

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"path/filepath"

	"github.com/dmz006/datawatch/internal/secfile"
)

// PushRegistrationsFile is the name of the file in the data folder.
const PushRegistrationsFile = "push_registrations.json"

// OpenPushStore loads the saved push registrations from dataDir and saves
// later changes there. Call it before the server serves requests. When an
// existing file cannot be read it is left as it is and nothing is saved.
func OpenPushStore(dataDir string, key []byte) error {
	return globalPushHub.openStore(filepath.Join(dataDir, PushRegistrationsFile), key)
}

func (h *pushHub) openStore(path string, key []byte) error {
	var saved []pushRegistration
	data, err := secfile.ReadFile(path, key)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return fmt.Errorf("push registrations not loaded; the file is kept and changes are not saved: %w", err)
	default:
		// The decode error is dropped: it can quote a value from the file.
		if json.Unmarshal(data, &saved) != nil {
			return fmt.Errorf("push registrations not loaded: %s cannot be decoded; it is kept and changes are not saved", path)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.registered = saved
	h.storePath, h.storeKey = path, key
	return nil
}

// saveLocked writes the registrations to the file. Callers hold h.mu.
func (h *pushHub) saveLocked() {
	if h.storePath == "" {
		return
	}
	data, err := json.Marshal(h.registered)
	if err == nil {
		err = secfile.WriteFile(h.storePath, data, 0600, h.storeKey)
	}
	if err != nil {
		log.Printf("[warn] push registrations not saved; a daemon restart will not keep this change: %v", err)
	}
}
