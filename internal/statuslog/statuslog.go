// Package statuslog is an append-only log of status history: what changed on
// which object, when, and who moved it. Nothing is ever edited, deleted,
// rotated or pruned.
//
// A record is one JSON line. Without a key the file is those lines. With a
// 32-byte key the same lines go through secfile's encrypted log writer.
//
// A half-written tail is dropped when the log is opened, and a gap entry
// records the loss. Damage anywhere else makes Open fail with ErrDamaged and
// leaves the file as it is.
//
// One Log is safe for concurrent use. Only one Log, in one process, may have
// a file open at a time.
package statuslog

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"sort"
	"sync"
	"time"

	"golang.org/x/crypto/chacha20poly1305"

	"github.com/dmz006/datawatch/internal/secfile"
)

// Level is the kind of object an entry is about.
type Level string

// The levels. There are no others.
const (
	LevelProject    Level = "project"
	LevelPlan       Level = "plan"
	LevelAutomation Level = "automation"
	LevelMember     Level = "member"
	LevelAutomaton  Level = "automaton"
	LevelStory      Level = "story"
	LevelTask       Level = "task"
	LevelSession    Level = "session"
)

func (l Level) valid() bool {
	switch l {
	case LevelProject, LevelPlan, LevelAutomation, LevelMember,
		LevelAutomaton, LevelStory, LevelTask, LevelSession:
		return true
	}
	return false
}

// Type says what an entry records.
type Type string

// The entry types.
const (
	TypeStatus      Type = "status"
	TypeCreated     Type = "created"
	TypeRemoved     Type = "removed"
	TypeMoved       Type = "moved"
	TypePath        Type = "path" // path set or changed
	TypeLinkAdded   Type = "link_added"
	TypeLinkRemoved Type = "link_removed"
	TypeOrder       Type = "order"
	TypeReset       Type = "reset"
	TypeMark        Type = "mark" // Detail is a MarkDetail
	// TypeBaseline records an object that already existed. When it entered
	// that state is unknown: see Entry.Start.
	TypeBaseline Type = "baseline"
	TypeGap      Type = "gap" // history was lost here; Detail is a GapDetail
)

// The marks a TypeMark entry can carry.
const (
	MarkPauseOn     = "pause_on"
	MarkPauseOff    = "pause_off"
	MarkDaemonStart = "daemon_start"
	MarkDaemonStop  = "daemon_stop"
)

// The causes the log puts in a gap entry.
const (
	CauseTornTail     = "torn_tail"
	CauseAppendFailed = "append_failed"
)

var (
	// ErrDamaged means the file is damaged somewhere other than a
	// half-written tail, or a sealed file cannot be read with this key.
	ErrDamaged = errors.New("statuslog: log is damaged")
	// ErrSealing means the key does not fit how the file is stored.
	ErrSealing = errors.New("statuslog: key does not match how the file is stored")
	// ErrInvalid means an entry was refused.
	ErrInvalid = errors.New("statuslog: invalid entry")
	// ErrClosed means the log was closed.
	ErrClosed = errors.New("statuslog: log is closed")
)

// Parent is an object above the entry's object, as it was at the time.
type Parent struct {
	Level Level  `json:"level"`
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}

// Entry is one record. Mark and gap entries may name no object (Level and
// ObjectID both empty); every other type must name one.
type Entry struct {
	Seq        uint64    `json:"seq"`  // set by the log
	Time       time.Time `json:"time"` // when written; set by the log
	Type       Type      `json:"type"`
	Level      Level     `json:"level,omitempty"`
	ObjectID   string    `json:"object_id,omitempty"`
	Title      string    `json:"title,omitempty"`
	Parents    []Parent  `json:"parents,omitempty"`
	OldValue   string    `json:"old_value,omitempty"` // engine value
	NewValue   string    `json:"new_value,omitempty"` // engine value
	Code       string    `json:"code,omitempty"`
	Kind       string    `json:"kind,omitempty"`
	Path       string    `json:"path,omitempty"`
	Step       string    `json:"step,omitempty"`
	Fork       string    `json:"fork,omitempty"`
	Mover      string    `json:"mover,omitempty"`
	ReasonCode string    `json:"reason_code,omitempty"`
	Actor      string    `json:"actor,omitempty"`
	CallerType string    `json:"caller_type,omitempty"`
	Attempt    int       `json:"attempt,omitempty"`
	SessionID  string    `json:"session_id,omitempty"`
	// Detail holds what only some types need, such as a reset's from, to,
	// why, what was stopped and cleared values; an order change's list, old
	// and new place; or a link's two ends. It is stored compacted.
	Detail json.RawMessage `json:"detail,omitempty"`
}

// Start returns when what the entry records began. It reports false for a
// baseline, whose start is unknown; Time is only when the entry was written.
func (e Entry) Start() (time.Time, bool) {
	if e.Type == TypeBaseline {
		return time.Time{}, false
	}
	return e.Time, true
}

// MarkDetail is the Detail of a mark entry.
type MarkDetail struct {
	Mark string `json:"mark"`
}

// GapDetail is the Detail of a gap entry written by the log.
type GapDetail struct {
	Cause        string `json:"cause"`
	DroppedBytes int    `json:"dropped_bytes,omitempty"` // size on disk of a dropped tail
}

func (e Entry) check() error {
	switch e.Type {
	case TypeMark:
		var d MarkDetail
		if err := json.Unmarshal(e.Detail, &d); err != nil {
			return fmt.Errorf("%w: mark detail: %v", ErrInvalid, err)
		}
		switch d.Mark {
		case MarkPauseOn, MarkPauseOff, MarkDaemonStart, MarkDaemonStop:
		default:
			return fmt.Errorf("%w: unknown mark %q", ErrInvalid, d.Mark)
		}
	case TypeGap:
	case TypeStatus, TypeCreated, TypeRemoved, TypeMoved, TypePath, TypeLinkAdded,
		TypeLinkRemoved, TypeOrder, TypeReset, TypeBaseline:
		if e.ObjectID == "" {
			return fmt.Errorf("%w: %s entry names no object", ErrInvalid, e.Type)
		}
	default:
		return fmt.Errorf("%w: unknown type %q", ErrInvalid, e.Type)
	}
	if (e.Level != "" || e.ObjectID != "") && (!e.Level.valid() || e.ObjectID == "") {
		return fmt.Errorf("%w: level %q with object id %q", ErrInvalid, e.Level, e.ObjectID)
	}
	if len(e.Detail) > 0 && !json.Valid(e.Detail) {
		return fmt.Errorf("%w: detail is not JSON", ErrInvalid)
	}
	for _, p := range e.Parents {
		if !p.Level.valid() || p.ID == "" {
			return fmt.Errorf("%w: parent level %q with id %q", ErrInvalid, p.Level, p.ID)
		}
	}
	return nil
}

type objectKey struct {
	level Level
	id    string
}

type record struct {
	seq  uint64
	line []byte // the stored JSON; each read decodes its own copy
}

type appender interface {
	write(rec []byte) error
	close() error
}

// Log is an open status history log. It keeps every record in memory.
type Log struct {
	mu       sync.Mutex
	path     string
	key      []byte
	openSink func(path string) (appender, error)
	sink     appender // nil until the next write
	size     int64    // file length up to the last good record
	last     uint64   // sequence of that record
	failed   bool     // an append failed and no gap records it yet
	closed   bool
	history  map[objectKey][]record // key {"",""} holds entries with no object
	values   map[objectKey]record   // the record that last set each value
}

// Open opens the log at path, creating it if it is missing. A nil key means
// plain text; otherwise the key must be 32 bytes. The folder must exist.
func Open(path string, key []byte) (*Log, error) {
	if key != nil && len(key) != 32 {
		return nil, fmt.Errorf("%w: key must be 32 bytes, got %d", ErrSealing, len(key))
	}
	l := &Log{
		path:    path,
		key:     slices.Clone(key),
		history: map[objectKey][]record{},
		values:  map[objectKey]record{},
	}
	l.openSink = func(p string) (appender, error) { return openFileSink(p, l.key) }

	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		err = secfile.WriteFileDurable(path, nil, 0o600, nil)
	}
	if err != nil {
		return nil, fmt.Errorf("statuslog: %w", err)
	}
	var text []byte
	var good int
	if l.key == nil {
		if secfile.IsEncryptedLog(raw) {
			return nil, fmt.Errorf("%w: %s is sealed and no key was given", ErrSealing, path)
		}
		good = bytes.LastIndexByte(raw, '\n') + 1
		text = raw[:good]
	} else if text, good, err = l.unseal(raw); err != nil {
		return nil, err
	}
	if err := l.load(text); err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, fmt.Errorf("statuslog: %w", err)
	}
	l.size = int64(good)
	if good < len(raw) {
		if err := l.repair(raw[:good], GapDetail{Cause: CauseTornTail, DroppedBytes: len(raw) - good}); err != nil {
			return nil, fmt.Errorf("statuslog: drop torn tail: %w", err)
		}
	}
	return l, nil
}

// load indexes the complete lines of text. Sequences start at 1 with no hole.
func (l *Log) load(text []byte) error {
	for len(text) > 0 {
		line, rest, _ := bytes.Cut(text, []byte{'\n'})
		text = rest
		var e Entry
		if err := json.Unmarshal(line, &e); err != nil {
			return fmt.Errorf("%w: %s: record after sequence %d: %v", ErrDamaged, l.path, l.last, err)
		}
		if e.Seq != l.last+1 {
			return fmt.Errorf("%w: %s: sequence %d follows %d", ErrDamaged, l.path, e.Seq, l.last)
		}
		l.index(e, bytes.Clone(line))
	}
	return nil
}

func (l *Log) index(e Entry, line []byte) {
	k := objectKey{e.Level, e.ObjectID}
	r := record{e.Seq, line}
	l.history[k] = append(l.history[k], r)
	if e.ObjectID != "" && (e.Type == TypeStatus || e.NewValue != "" || e.Code != "" || e.Kind != "") {
		l.values[k] = r
	}
	l.last = e.Seq
}

// The framing of secfile's encrypted log: a header, then blocks, each a
// 4-byte little-endian length followed by nonce and ciphertext.
const (
	sealedMagic   = "DWLOG1\n"
	blockOverhead = chacha20poly1305.NonceSizeX + chacha20poly1305.Overhead
	// sealChunk stays under the size at which the writer cuts a block by
	// itself, so that every block it writes is one Write and Flush here.
	sealChunk = 4000
)

func blockLenOK(n int) bool { return n > blockOverhead && n <= sealChunk+blockOverhead }

// unseal returns the plain text of the complete records in raw and how many
// bytes of raw hold them. secfile's reader decrypts; it fails on a half
// block, so it is only given whole ones. It does not change the file at l.path.
func (l *Log) unseal(raw []byte) ([]byte, int, error) {
	if len(raw) < len(sealedMagic) && bytes.HasPrefix([]byte(sealedMagic), raw) {
		return nil, 0, nil // empty, or cut inside the header
	}
	if !secfile.IsEncryptedLog(raw) {
		return nil, 0, fmt.Errorf("%w: %s is not a sealed log and a key was given", ErrSealing, l.path)
	}
	// plainEnd[n] is where in raw the first n bytes of plain text end.
	plainEnd := map[int]int{0: len(sealedMagic)}
	off, plain := len(sealedMagic), 0
	for off+4 <= len(raw) {
		n := int(binary.LittleEndian.Uint32(raw[off:]))
		if !blockLenOK(n) || off+4+n > len(raw) {
			break
		}
		off += 4 + n
		plain += n - blockOverhead
		plainEnd[plain] = off
	}
	if !isTornBlock(raw[off:]) {
		return nil, 0, fmt.Errorf("%w: %s: bad block at byte %d", ErrDamaged, l.path, off)
	}
	src := l.path
	if off < len(raw) {
		src = l.path + ".repair"
		if err := os.WriteFile(src, raw[:off], 0o600); err != nil {
			return nil, 0, fmt.Errorf("statuslog: %w", err)
		}
		defer os.Remove(src) //nolint:errcheck // a leftover is overwritten next time
	}
	r, err := secfile.NewEncryptedLogReader(src, l.key)
	if err != nil {
		return nil, 0, fmt.Errorf("statuslog: %w", err)
	}
	defer r.Close() //nolint:errcheck // read only
	all, err := r.ReadAll()
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %s (or the key is wrong): %v", ErrDamaged, l.path, err)
	}
	// A long record spans blocks; blocks after the last newline are part of
	// a record that was never finished.
	cut := bytes.LastIndexByte(all, '\n') + 1
	good, ok := plainEnd[cut]
	if !ok {
		return nil, 0, fmt.Errorf("%w: %s: a record does not end with its block", ErrDamaged, l.path)
	}
	return all[:cut], good, nil
}

// isTornBlock reports whether rest, which is not a whole block, can be what an
// interrupted write left: nothing, zeros, or the start of one block. A length
// damaged in mid-file can also point past the end; it is told apart by a
// later block that ends exactly where the file does.
func isTornBlock(rest []byte) bool {
	if len(rest) < 4 || len(bytes.Trim(rest, "\x00")) == 0 {
		return true
	}
	if !blockLenOK(int(binary.LittleEndian.Uint32(rest))) {
		return false
	}
	for p := 4; p+4 < len(rest); p++ {
		n := int(binary.LittleEndian.Uint32(rest[p:]))
		if blockLenOK(n) && p+4+n == len(rest) {
			return false
		}
	}
	return true
}

type fileSink struct {
	f *os.File                    // writes plain text; syncs either kind
	w *secfile.EncryptedLogWriter // nil for plain text
}

func openFileSink(path string, key []byte) (appender, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	s := &fileSink{f: f}
	if key == nil {
		return s, nil
	}
	// The writer empties a file whose header it cannot read, so read it
	// here first and go no further unless it is empty or a sealed log.
	hdr := make([]byte, len(sealedMagic))
	n, err := f.ReadAt(hdr, 0)
	if (err != nil && !errors.Is(err, io.EOF)) || (n != 0 && string(hdr[:n]) != sealedMagic) {
		_ = f.Close()
		return nil, fmt.Errorf("%w: %s: bad header (%v)", ErrDamaged, path, err)
	}
	if s.w, err = secfile.NewEncryptedLogWriter(path, key); err != nil {
		_ = f.Close()
		return nil, err
	}
	return s, nil
}

// write appends one record and syncs it to disk.
func (s *fileSink) write(rec []byte) error {
	if s.w == nil {
		if _, err := s.f.Write(rec); err != nil {
			return err
		}
	}
	for s.w != nil && len(rec) > 0 {
		n := min(len(rec), sealChunk)
		if _, err := s.w.Write(rec[:n]); err != nil {
			return err
		}
		// Flush drops its buffer even when it fails, so a failed record
		// cannot come out later, on Close.
		if err := s.w.Flush(); err != nil {
			return err
		}
		rec = rec[n:]
	}
	return s.f.Sync()
}

func (s *fileSink) close() error {
	var err error
	if s.w != nil {
		err = s.w.Close()
	}
	return errors.Join(err, s.f.Close())
}

func (l *Log) dropSink() error {
	if l.sink == nil {
		return nil
	}
	err := l.sink.close()
	l.sink = nil
	return err
}

// encode gives e the next sequence and the time, and returns its line.
func (l *Log) encode(e Entry) (Entry, []byte, error) {
	e.Seq, e.Time = l.last+1, time.Now().UTC()
	line, err := json.Marshal(e)
	if err != nil {
		return Entry{}, nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return e, line, nil
}

func (l *Log) encodeGap(d GapDetail) (Entry, []byte, error) {
	detail, err := json.Marshal(d)
	if err != nil {
		return Entry{}, nil, err
	}
	return l.encode(Entry{Type: TypeGap, Detail: detail})
}

// put writes one encoded record at the end of the file and indexes it.
func (l *Log) put(e Entry, line []byte) error {
	if l.sink == nil {
		s, err := l.openSink(l.path)
		if err != nil {
			return err
		}
		l.sink = s
	}
	err := l.sink.write(append(slices.Clip(line), '\n'))
	var fi os.FileInfo
	if err == nil {
		fi, err = os.Stat(l.path)
	}
	if err != nil {
		_ = l.dropSink() // the first error is the one worth reporting
		return err
	}
	l.size = fi.Size()
	l.index(e, line)
	return nil
}

// repair replaces the file, in one rename, with good followed by a gap
// entry. A stop part way leaves the old file, so the loss is found again.
func (l *Log) repair(good []byte, d GapDetail) error {
	if err := l.dropSink(); err != nil {
		return err
	}
	tmp := l.path + ".repair"
	if err := os.WriteFile(tmp, good, 0o600); err != nil {
		return err
	}
	defer os.Remove(tmp) //nolint:errcheck // a leftover is overwritten next time
	e, line, err := l.encodeGap(d)
	if err != nil {
		return err
	}
	s, err := l.openSink(tmp)
	if err != nil {
		return err
	}
	if err := errors.Join(s.write(append(slices.Clip(line), '\n')), s.close()); err != nil {
		return err
	}
	data, err := os.ReadFile(tmp)
	if err != nil {
		return err
	}
	if err := secfile.WriteFileDurable(l.path, data, 0o600, nil); err != nil {
		return err
	}
	l.size = int64(len(data))
	l.index(e, line)
	return nil
}

// recordFailure writes the gap owed for a failed append, first removing
// whatever that append left in the file.
func (l *Log) recordFailure() error {
	fi, err := os.Stat(l.path)
	if err != nil {
		return err
	}
	d := GapDetail{Cause: CauseAppendFailed}
	switch {
	case fi.Size() < l.size:
		return fmt.Errorf("%w: %s is shorter than what was written", ErrDamaged, l.path)
	case fi.Size() > l.size:
		raw, err := os.ReadFile(l.path)
		if err != nil {
			return err
		}
		if int64(len(raw)) < l.size {
			return fmt.Errorf("%w: %s is shorter than what was written", ErrDamaged, l.path)
		}
		return l.repair(raw[:l.size], d)
	}
	e, line, err := l.encodeGap(d)
	if err != nil {
		return err
	}
	return l.put(e, line)
}

// Append writes e, syncs it to disk and returns it with the Seq and Time the
// log gave it. On an error the entry is not in the log, and the next append
// that works is preceded by a gap entry.
func (l *Log) Append(e Entry) (Entry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return Entry{}, ErrClosed
	}
	out, err := l.append(e)
	if err != nil {
		l.failed = true
		return Entry{}, fmt.Errorf("statuslog: append: %w", err)
	}
	return out, nil
}

func (l *Log) append(e Entry) (Entry, error) {
	if err := e.check(); err != nil {
		return Entry{}, err
	}
	if l.failed {
		if err := l.recordFailure(); err != nil {
			return Entry{}, err
		}
		l.failed = false
	}
	e, line, err := l.encode(e)
	if err != nil {
		return Entry{}, err
	}
	if err := l.put(e, line); err != nil {
		return Entry{}, err
	}
	return decode(line) // shares no memory with the caller's entry
}

func decode(line []byte) (Entry, error) {
	var e Entry
	if err := json.Unmarshal(line, &e); err != nil {
		return Entry{}, fmt.Errorf("statuslog: %w", err)
	}
	return e, nil
}

// History returns one object's entries with a sequence above after, oldest
// first, at most limit of them (all of them if limit is 0 or less). An empty
// level and id read the entries that name no object: gaps and global marks.
// A gap is not repeated in each object's history.
func (l *Log) History(level Level, id string, after uint64, limit int) ([]Entry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	all := l.history[objectKey{level, id}]
	all = all[sort.Search(len(all), func(i int) bool { return all[i].seq > after }):]
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	out := make([]Entry, 0, len(all))
	for _, r := range all {
		e, err := decode(r.line)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// Last returns the entry that holds the last value written for an object: its
// latest status entry, or later entry carrying a new value, code or kind. It
// reports false if no value was ever written.
func (l *Log) Last(level Level, id string) (Entry, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.values[objectKey{level, id}]
	if !ok {
		return Entry{}, false, nil
	}
	e, err := decode(r.line)
	return e, err == nil, err
}

// Has reports whether an object has any entry.
func (l *Log) Has(level Level, id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.history[objectKey{level, id}]) > 0
}

// Close closes the file. Reads still work; appends return ErrClosed.
func (l *Log) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	return l.dropSink()
}
