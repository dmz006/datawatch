package trust

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/secfile"
)

type Kind string

const (
	StartWork      Kind = "start_work"
	RetryOrReset   Kind = "retry_or_reset"
	Hold           Kind = "hold"
	Land           Kind = "land"
	Release        Kind = "release"
	RemoveWorkArea Kind = "remove_work_area"
	CloseRecord    Kind = "close_record"
	OpenPaidLanes  Kind = "open_paid_lanes"
)

type Level string

const (
	RecordOnly Level = "record_only"
	AskFirst   Level = "ask_first"
	ActAndTell Level = "act_and_tell"
	Act        Level = "act"
)

var kinds = map[Kind]bool{
	StartWork: true, RetryOrReset: true, Hold: true, Land: true,
	Release: true, RemoveWorkArea: true, CloseRecord: true, OpenPaidLanes: true,
}

var levels = map[Level]bool{RecordOnly: true, AskFirst: true, ActAndTell: true, Act: true}

var (
	ErrUnknown = errors.New("unknown trust kind, level or project")
	errNoStore = errors.New("the trust levels are not open")
)

type Change struct {
	From   Level     `json:"from"`
	To     Level     `json:"to"`
	At     time.Time `json:"at"`
	Actor  string    `json:"actor"`
	Reason string    `json:"reason"`
}

type entry struct {
	Level   Level    `json:"level"`
	History []Change `json:"history"`
}

type records struct {
	Projects map[string]map[Kind]entry `json:"projects"`
}

type Store struct {
	path    string
	key     []byte
	saveKey func() error
	now     func() time.Time

	mu    sync.Mutex
	data  records
	fault error
}

func Open(path string, key []byte, adopt bool, saveKey func() error) *Store {
	s := &Store{path: path, key: key, saveKey: saveKey, now: time.Now}
	if s.fault = s.load(adopt); s.fault != nil {
		s.data = records{}
	}
	return s
}

func (s *Store) load(adopt bool) error {
	raw, err := os.ReadFile(filepath.Clean(s.path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	plain, sealed := raw, secfile.IsEncrypted(raw)
	switch {
	case s.key == nil:
	case sealed:
		if plain, err = secfile.Decrypt(raw, s.key); err != nil {
			return err
		}
	case !adopt:
		return errors.New("the file is plain on a secure install, which is a foreign write")
	}
	if err := json.Unmarshal(plain, &s.data); err != nil {
		return err
	}
	if s.key != nil && !sealed {
		return s.write(s.data)
	}
	return nil
}

func (s *Store) write(next records) error {
	if s.saveKey != nil {
		if err := s.saveKey(); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(next)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(s.path), 0o700)
	}
	if err == nil {
		err = secfile.WriteFileDurable(s.path, raw, 0o600, s.key)
	}
	return err
}

func (s *Store) Fault() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fault
}

func (s *Store) Level(project string, kind Kind) Level {
	if s == nil {
		return RecordOnly
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.levelLocked(project, kind)
}

func (s *Store) levelLocked(project string, kind Kind) Level {
	level := s.data.Projects[project][kind].Level
	if project == "" || !kinds[kind] || !levels[level] {
		return RecordOnly
	}
	return level
}

func (s *Store) History(project string, kind Kind) []Change {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.data.Projects[project][kind].History)
}

func (s *Store) Set(project string, kind Kind, level Level, actor, reason string) error {
	if s == nil {
		return errNoStore
	}
	if project == "" || !kinds[kind] || !levels[level] {
		return ErrUnknown
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault != nil {
		return s.fault
	}
	next := records{Projects: map[string]map[Kind]entry{}}
	for p, byKind := range s.data.Projects {
		next.Projects[p] = maps.Clone(byKind)
	}
	if next.Projects[project] == nil {
		next.Projects[project] = map[Kind]entry{}
	}
	change := Change{From: s.levelLocked(project, kind), To: level, At: s.now().UTC(), Actor: actor, Reason: reason}
	history := append(slices.Clip(next.Projects[project][kind].History), change)
	next.Projects[project][kind] = entry{Level: level, History: history}
	if err := s.write(next); err != nil {
		return err
	}
	s.data = next
	return nil
}
