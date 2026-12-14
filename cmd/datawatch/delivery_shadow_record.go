package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/secfile"
)

// shadowRecord is what is kept of a request that was recorded and not delivered: never the ask text.
type shadowRecord struct {
	Key      string               `json:"key"`
	Kind     delivery.RequestKind `json:"kind"`
	Role     delivery.Role        `json:"role"`
	Scope    delivery.Scope       `json:"scope"`
	At       time.Time            `json:"at"`
	AskBytes int                  `json:"ask_bytes"`
}

type shadowRecordFile struct {
	Requests []shadowRecord `json:"requests"`
}

type shadowStore struct {
	path string
	key  []byte
	file shadowRecordFile
	// writable is false while the file on disk must be left as it is.
	writable bool
}

func shadowRecordPath(cfg *config.Config) string {
	return filepath.Join(expandHome(cfg.DataDir), delivery.HeartbeatDir, "shadow-requests.json")
}

// openShadowStore reads what earlier runs recorded, treating the file as openLists treats its own.
func openShadowStore(path string, key []byte, adopt bool) *shadowStore {
	s := &shadowStore{path: path, key: key}
	data, err := os.ReadFile(path) // #nosec G304 -- a fixed name under the data folder
	if errors.Is(err, fs.ErrNotExist) {
		s.writable = true
		return s
	}
	if err != nil {
		return s.leave(err)
	}
	plain := data
	switch {
	case key == nil:
	case secfile.IsEncrypted(data):
		if plain, err = secfile.Decrypt(data, key); err != nil {
			return s.leave(err)
		}
	case !adopt:
		return s.leave(errors.New("it is plain on a secure install, which is a foreign write"))
	}
	var file shadowRecordFile
	if err := json.Unmarshal(plain, &file); err != nil {
		return s.leave(err)
	}
	s.file, s.writable = file, true
	if key != nil && !secfile.IsEncrypted(data) {
		s.save()
	}
	return s
}

func (s *shadowStore) leave(err error) *shadowStore {
	log.Printf("[delivery] %s is left as it is, so record-only requests are kept in memory only: %v", s.path, err)
	return s
}

func (s *shadowStore) keys() map[string]bool {
	out := map[string]bool{}
	for _, r := range s.file.Requests {
		out[r.Key] = true
	}
	return out
}

// add is a no-op on a nil store, so a source with nowhere to keep records still logs them.
func (s *shadowStore) add(r shadowRecord) {
	if s == nil {
		return
	}
	s.file.Requests = append(s.file.Requests, r)
	s.save()
}

func (s *shadowStore) save() {
	if !s.writable {
		return
	}
	data, err := json.Marshal(s.file)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(s.path), 0o700)
	}
	if err == nil {
		err = secfile.WriteFileDurable(s.path, data, 0o600, s.key)
	}
	if err != nil {
		log.Printf("[delivery] saving the record-only requests: %v", err)
	}
}
