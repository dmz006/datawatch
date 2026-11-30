// Package statuslog is an append-only log of status history: what changed on
// which object, when, and who moved it. Nothing is ever edited, deleted,
// rotated or pruned.
//
// A record is one line: the entry's JSON, a tab and the CRC-32 of the JSON in
// eight hex digits. Without a key the file is those lines. With a 32-byte key
// the same lines go through secfile's encrypted log writer, after a first
// block that lets a wrong key be told apart from a log with no entry.
//
// A half-written tail is dropped when the log is opened, and a gap entry
// records the loss. The dropped bytes are first saved in a file beside the log
// (the log's name, ".dropped-", where they were and a hash of them). Damage
// anywhere else makes Open fail with ErrDamaged and leaves the file as it is.
//
// One Log is safe for concurrent use. A lock on a second file (the log's name
// and ".lock") lets only one Log have a log open at a time. A log whose file is
// removed, replaced or resized by something else refuses to write to it again.
package statuslog

import (
	"bufio"
	"bytes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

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

// levels is every level there is.
var levels = []Level{LevelProject, LevelPlan, LevelAutomation, LevelMember,
	LevelAutomaton, LevelStory, LevelTask, LevelSession}

func (l Level) valid() bool { return slices.Contains(levels, l) }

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
	// ErrInUse means another Log has the file open.
	ErrInUse = errors.New("statuslog: log is in use")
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
// baseline and a gap, whose start is unknown; Time is only when the entry was
// written.
func (e Entry) Start() (time.Time, bool) {
	if e.Type == TypeBaseline || e.Type == TypeGap {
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

// lostAppend reports whether e is the gap for an entry that was not written.
func (e Entry) lostAppend() bool {
	var d GapDetail
	return e.Type == TypeGap && json.Unmarshal(e.Detail, &d) == nil && d.Cause == CauseAppendFailed
}

// validText reports whether e can be stored as it is. JSON would rewrite text
// that is not UTF-8.
func (e Entry) validText() bool {
	texts := []string{e.ObjectID, e.Title, e.OldValue, e.NewValue, e.Code, e.Kind, e.Path,
		e.Step, e.Fork, e.Mover, e.ReasonCode, e.Actor, e.CallerType, e.SessionID}
	for _, p := range e.Parents {
		texts = append(texts, p.ID, p.Title)
	}
	return utf8.Valid(e.Detail) &&
		!slices.ContainsFunc(texts, func(s string) bool { return !utf8.ValidString(s) })
}

func (e Entry) check() error {
	if !e.validText() {
		return fmt.Errorf("%w: text is not valid UTF-8", ErrInvalid)
	}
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

// lastValue is the record that last set an object's value, and that value.
type lastValue struct {
	record
	value string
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
	aead     cipher.AEAD // opens sealed blocks; nil for plain text
	openSink func(path string) (appender, error)
	sink     appender // nil until the next write
	lock     *os.File // held from before the first read until Close
	file     *os.File // the log; held open so that its identity is not reused
	size     int64    // file length up to the last good record
	limit    int64    // how long a failed write may have left the file
	changed  error    // set for good once something else changed the file
	last     uint64   // sequence of the last record
	failed   bool     // an entry was lost and no gap records it yet
	marked   bool     // the last record is the gap for a lost entry
	closed   bool
	history  map[objectKey][]record // key {"",""} holds entries with no object
	values   map[objectKey]lastValue
}

// Open opens the log at path, creating it if it is missing. A nil key means
// plain text; otherwise the key must be 32 bytes. The folder must exist. It
// returns ErrInUse while another Log has the file open.
func Open(path string, key []byte) (_ *Log, err error) {
	if key != nil && len(key) != 32 {
		return nil, fmt.Errorf("%w: key must be 32 bytes, got %d", ErrSealing, len(key))
	}
	l := &Log{
		path:    path,
		key:     slices.Clone(key),
		history: map[objectKey][]record{},
		values:  map[objectKey]lastValue{},
	}
	if l.key != nil {
		if l.aead, err = chacha20poly1305.NewX(l.key); err != nil {
			return nil, fmt.Errorf("statuslog: %w", err)
		}
	}
	l.openSink = func(p string) (appender, error) { return openFileSink(p, l.key) }
	if l.lock, err = lockFile(path + ".lock"); err != nil {
		return nil, fmt.Errorf("statuslog: %w", err)
	}
	defer func() {
		if err != nil {
			_ = l.release() // the first error is the one worth reporting
		}
	}()
	if err := l.start(); err != nil {
		return nil, err
	}
	return l, nil
}

// start reads the file and, if it ends in a torn tail, repairs it. Nothing is
// changed until all of it has been read.
func (l *Log) start() error {
	f, err := os.Open(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		if err = secfile.WriteFileDurable(l.path, nil, 0o600, nil); err == nil {
			f, err = os.Open(l.path)
		}
	}
	if err != nil {
		return fmt.Errorf("statuslog: %w", err)
	}
	l.file = f
	fi, err := f.Stat()
	if err != nil {
		return fmt.Errorf("statuslog: %w", err)
	}
	good, err := l.read(fi.Size())
	if err != nil {
		return err
	}
	if err := os.Chmod(l.path, 0o600); err != nil {
		return fmt.Errorf("statuslog: %w", err)
	}
	l.size, l.limit = good, fi.Size()
	var gap *GapDetail
	if good < fi.Size() {
		gap = &GapDetail{Cause: CauseTornTail, DroppedBytes: int(fi.Size() - good)}
	}
	if gap != nil || l.needsKeyCheck() {
		if err := l.rewrite(gap); err != nil {
			return fmt.Errorf("statuslog: repair: %w", err)
		}
	}
	return nil
}

// read indexes the complete records in the first size bytes of the file, a line
// or a block at a time, and returns how many bytes hold them.
func (l *Log) read(size int64) (int64, error) {
	head := make([]byte, min(size, int64(len(sealedMagic))))
	if _, err := l.file.ReadAt(head, 0); err != nil {
		return 0, fmt.Errorf("statuslog: %w", err)
	}
	if l.key != nil {
		return l.readSealed(size, head)
	}
	if secfile.IsEncryptedLog(head) {
		return 0, fmt.Errorf("%w: %s is sealed and no key was given", ErrSealing, l.path)
	}
	return l.readPlain(size)
}

func (l *Log) readPlain(size int64) (int64, error) {
	r := bufio.NewReader(io.NewSectionReader(l.file, 0, size))
	var good int64
	for {
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return good, nil // what is left has no newline: a torn tail
		}
		if err != nil {
			return 0, fmt.Errorf("statuslog: %w", err)
		}
		if err := l.load(line[:len(line)-1]); err != nil {
			return 0, err
		}
		good += int64(len(line))
	}
}

// load checks and indexes one stored line, given without its newline.
// Sequences start at 1 with no hole.
func (l *Log) load(line []byte) error {
	if l.last == 0 && string(line) == keyCheck {
		return nil // kept when a sealed log is unsealed
	}
	text, ok := unframe(line)
	if !ok {
		return fmt.Errorf("%w: %s: record after sequence %d: bad checksum", ErrDamaged, l.path, l.last)
	}
	var e Entry
	if err := json.Unmarshal(text, &e); err != nil {
		return fmt.Errorf("%w: %s: record after sequence %d: %v", ErrDamaged, l.path, l.last, err)
	}
	if e.Seq != l.last+1 {
		return fmt.Errorf("%w: %s: sequence %d follows %d", ErrDamaged, l.path, e.Seq, l.last)
	}
	l.index(e, bytes.Clone(text))
	return nil
}

// frame returns text as a stored line.
func frame(text []byte) []byte {
	return fmt.Appendf(slices.Clip(text), "\t%08x\n", crc32.ChecksumIEEE(text))
}

// unframe returns the text of a stored line if its checksum fits.
func unframe(line []byte) ([]byte, bool) {
	i := len(line) - len("\t01234567")
	if i < 0 || string(line[i:]) != fmt.Sprintf("\t%08x", crc32.ChecksumIEEE(line[:i])) {
		return nil, false
	}
	return line[:i], true
}

func (l *Log) index(e Entry, line []byte) {
	k := objectKey{e.Level, e.ObjectID}
	r := record{e.Seq, line}
	l.history[k] = append(l.history[k], r)
	if e.ObjectID != "" && (e.Type == TypeStatus || e.NewValue != "" || e.Code != "" || e.Kind != "") {
		v := lastValue{r, e.NewValue}
		if e.NewValue == "" && (e.Code != "" || e.Kind != "") {
			v.value = l.values[k].value // only the code or kind was written
		}
		l.values[k] = v
	}
	l.last = e.Seq
	l.marked = e.lostAppend()
}

// The framing of secfile's encrypted log: a header, then blocks, each a
// 4-byte little-endian length followed by nonce and ciphertext.
const (
	sealedMagic   = "DWLOG1\n"
	blockOverhead = chacha20poly1305.NonceSizeX + chacha20poly1305.Overhead
	// maxBlockText is the most plain text secfile's writer puts in a block, as
	// it does when a whole file is sealed in one go.
	maxBlockText = 4096
	// sealChunk stays under that size, at which the writer cuts a block by
	// itself, so that every block this log writes is one Write and Flush.
	sealChunk = 4000
	// keyCheck is the line in the first block of a sealed log. It is no record:
	// it is there so that a wrong key fails before there is any entry.
	keyCheck = "statuslog:key-check"
)

func blockLenOK(n int) bool { return n > blockOverhead && n <= maxBlockText+blockOverhead }

func (l *Log) needsKeyCheck() bool { return l.key != nil && l.size <= int64(len(sealedMagic)) }

// openBlock decrypts one block as secfile's reader does.
func (l *Log) openBlock(block []byte) ([]byte, bool) {
	n := l.aead.NonceSize()
	text, err := l.aead.Open(nil, block[:n], block[n:], nil)
	return text, err == nil
}

// readSealed is read for a sealed log. secfile's reader returns the whole file
// at once and fails on a half block, so the blocks are opened one at a time
// here.
func (l *Log) readSealed(size int64, head []byte) (int64, error) {
	if len(head) < len(sealedMagic) && strings.HasPrefix(sealedMagic, string(head)) {
		return 0, nil // empty, or cut inside the header
	}
	if !secfile.IsEncryptedLog(head) {
		return 0, fmt.Errorf("%w: %s is not a sealed log and a key was given", ErrSealing, l.path)
	}
	off := int64(len(sealedMagic))
	good := off
	r := bufio.NewReader(io.NewSectionReader(l.file, off, size-off))
	var text []byte     // the start of a record that is not finished
	unfinished := false // records were read past the last block that ended one
	for off+4 <= size {
		prefix, err := r.Peek(4)
		if err != nil {
			return 0, fmt.Errorf("statuslog: %w", err)
		}
		n := int(binary.LittleEndian.Uint32(prefix))
		if !blockLenOK(n) || off+4+int64(n) > size {
			break
		}
		block := make([]byte, 4+n)
		if _, err := io.ReadFull(r, block); err != nil {
			return 0, fmt.Errorf("statuslog: %w", err)
		}
		plain, ok := l.openBlock(block[4:])
		if !ok {
			return 0, fmt.Errorf("%w: %s: the block at byte %d does not decrypt (or the key is wrong)", ErrDamaged, l.path, off)
		}
		off += int64(len(block))
		from := len(text) // there is no newline before this
		text = append(text, plain...)
		for {
			i := bytes.IndexByte(text[from:], '\n')
			if i < 0 {
				break
			}
			if err := l.load(text[:from+i]); err != nil {
				return 0, err
			}
			text, from = text[from+i+1:], 0
			unfinished = true
		}
		if len(text) == 0 {
			good, unfinished = off, false
		}
	}
	if unfinished {
		return 0, fmt.Errorf("%w: %s: a record does not end with its block", ErrDamaged, l.path)
	}
	rest := make([]byte, size-off)
	if _, err := l.file.ReadAt(rest, off); err != nil {
		return 0, fmt.Errorf("statuslog: %w", err)
	}
	if !l.isTornBlock(rest) {
		return 0, fmt.Errorf("%w: %s: bad block at byte %d", ErrDamaged, l.path, off)
	}
	// Whole blocks past good are part of a record that was never finished.
	return good, nil
}

// isTornBlock reports whether rest, which is not a whole block, can be what an
// interrupted write left: nothing, zeros, or the start of one block. A length
// damaged in mid-file can also point past the end; it is told apart by a later
// block that decrypts, or one that ends exactly where the file does.
func (l *Log) isTornBlock(rest []byte) bool {
	if len(rest) < 4 || len(bytes.Trim(rest, "\x00")) == 0 {
		return true
	}
	if !blockLenOK(int(binary.LittleEndian.Uint32(rest))) {
		return false
	}
	for p := 4; p+4 < len(rest); p++ {
		n := int(binary.LittleEndian.Uint32(rest[p:]))
		if !blockLenOK(n) || p+4+n > len(rest) {
			continue
		}
		if p+4+n == len(rest) {
			return false
		}
		if _, ok := l.openBlock(rest[p+4 : p+4+n]); ok {
			return false
		}
	}
	return true
}

// syncFile is a variable so that a test can make it fail.
var syncFile = (*os.File).Sync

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
	// The writer empties a file with another header, so read it here first and
	// go no further unless the file is empty or a sealed log.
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
	return syncFile(s.f)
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

// encode gives e the next sequence and the time. It returns its line and the
// entry as that line stores it, which is what gets indexed.
func (l *Log) encode(e Entry) (Entry, []byte, error) {
	e.Seq, e.Time = l.last+1, time.Now().UTC()
	line, err := json.Marshal(e)
	if err != nil {
		return Entry{}, nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	stored, err := decode(line)
	if err != nil {
		return Entry{}, nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return stored, line, nil
}

func (l *Log) encodeGap(d GapDetail) (Entry, []byte, error) {
	detail, err := json.Marshal(d)
	if err != nil {
		return Entry{}, nil, err
	}
	return l.encode(Entry{Type: TypeGap, Detail: detail})
}

// checkFile reports whether the file at l.path is still the one this log holds,
// with a length from low to high. Once it is not, nothing more is written.
func (l *Log) checkFile(low, high int64) error {
	if l.changed != nil {
		return l.changed
	}
	now, err := os.Stat(l.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil {
		held, err := l.file.Stat()
		if err != nil {
			return err
		}
		if os.SameFile(now, held) && now.Size() >= low && now.Size() <= high {
			return nil
		}
	}
	l.changed = fmt.Errorf("%w: %s was removed, replaced or resized by something else", ErrDamaged, l.path)
	return l.changed
}

// onDisk is how many bytes the sink adds to the file for a line of n bytes.
func (l *Log) onDisk(n int) int64 {
	if l.key != nil {
		n += (n + sealChunk - 1) / sealChunk * (4 + blockOverhead)
	}
	return int64(n)
}

// put writes one encoded record at the end of the file and indexes it.
func (l *Log) put(e Entry, line []byte) error {
	if err := l.checkFile(l.size, l.size); err != nil {
		return err
	}
	if l.sink == nil {
		s, err := l.openSink(l.path)
		if err != nil {
			return err
		}
		l.sink = s
	}
	rec := frame(line)
	end := l.size + l.onDisk(len(rec))
	l.limit = end
	err := l.sink.write(rec)
	if err == nil {
		err = l.checkFile(end, end)
	}
	if err != nil {
		_ = l.dropSink() // the first error is the one worth reporting
		return err
	}
	l.size = end
	l.index(e, line)
	return nil
}

// droppedPath names the file that keeps bytes cut from the log at byte at. The
// same bytes get the same name, so a repair tried again makes no second copy.
func droppedPath(path string, at int64, dropped []byte) string {
	sum := sha256.Sum256(dropped)
	return fmt.Sprintf("%s.dropped-%d-%x", path, at, sum[:8])
}

// keepTail saves what follows the last good record, before it is cut.
func (l *Log) keepTail() error {
	fi, err := l.file.Stat()
	if err != nil || fi.Size() <= l.size {
		return err
	}
	tail := make([]byte, fi.Size()-l.size)
	if _, err := l.file.ReadAt(tail, l.size); err != nil {
		return err
	}
	return secfile.WriteFileDurable(droppedPath(l.path, l.size, tail), tail, 0o600, nil)
}

// copyHead writes the first n bytes of src to a new file at path.
func copyHead(path string, src io.ReaderAt, n int64) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.CopyN(f, io.NewSectionReader(src, 0, n), n)
	return errors.Join(err, f.Close())
}

// syncFolder makes a new name in dir survive a power loss. Windows cannot sync
// a folder.
func syncFolder(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// rewrite replaces the file, in one rename, with its good records, then the key
// check if a sealed log has no block yet, then a gap entry if gap is not nil.
// What it cuts is saved first. A stop part way leaves the old file, so the loss
// is found again.
func (l *Log) rewrite(gap *GapDetail) error {
	if err := l.dropSink(); err != nil {
		return err
	}
	if err := l.checkFile(l.size, l.limit); err != nil {
		return err
	}
	if err := l.keepTail(); err != nil {
		return fmt.Errorf("keep the bytes to be dropped: %w", err)
	}
	tmp := l.path + ".repair"
	if err := copyHead(tmp, l.file, l.size); err != nil {
		return err
	}
	defer os.Remove(tmp) //nolint:errcheck // a leftover is overwritten next time
	var added [][]byte
	if l.needsKeyCheck() {
		added = append(added, []byte(keyCheck+"\n"))
	}
	var e Entry
	var line []byte
	if gap != nil {
		var err error
		if e, line, err = l.encodeGap(*gap); err != nil {
			return err
		}
		added = append(added, frame(line))
	}
	s, err := l.openSink(tmp)
	if err != nil {
		return err
	}
	for i := 0; i < len(added) && err == nil; i++ {
		err = s.write(added[i])
	}
	if err := errors.Join(err, s.close()); err != nil {
		return err
	}
	fi, err := os.Stat(tmp)
	if err != nil {
		return err
	}
	if err := l.checkFile(l.size, l.limit); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		_ = l.file.Close() // an open file cannot be replaced there
	}
	if err := os.Rename(tmp, l.path); err != nil {
		return err
	}
	f, err := os.Open(l.path)
	if err != nil {
		return err
	}
	_ = l.file.Close() // read only
	l.file = f
	l.size, l.limit = fi.Size(), fi.Size()
	if gap != nil {
		l.index(e, line)
	}
	return syncFolder(filepath.Dir(l.path))
}

// recordFailure writes the gap owed for a lost entry, first removing whatever a
// failed write left in the file.
func (l *Log) recordFailure() error {
	if err := l.checkFile(l.size, l.limit); err != nil {
		return err
	}
	fi, err := os.Stat(l.path)
	if err != nil {
		return err
	}
	d := GapDetail{Cause: CauseAppendFailed}
	if fi.Size() > l.size {
		return l.rewrite(&d)
	}
	e, line, err := l.encodeGap(d)
	if err != nil {
		return err
	}
	return l.put(e, line)
}

// settle writes the gap that is owed, if one is.
func (l *Log) settle() error {
	if !l.failed {
		return nil
	}
	if err := l.recordFailure(); err != nil {
		return err
	}
	l.failed = false
	return nil
}

// refuse marks the gap for an entry that is not accepted, at once. One mark
// covers entries lost in a row.
func (l *Log) refuse(why error) error {
	if l.marked && !l.failed {
		return why
	}
	l.failed = true
	return errors.Join(why, l.settle())
}

// Append writes e, syncs it to disk and returns it with the Seq and Time the
// log gave it. On an error the caller must take the entry as not written, and a
// gap entry marks the loss: at once for a refused entry, otherwise before the
// next entry that is written, or on Close.
func (l *Log) Append(e Entry) (Entry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return Entry{}, ErrClosed
	}
	out, err := l.append(e)
	if err != nil {
		return Entry{}, fmt.Errorf("statuslog: append: %w", err)
	}
	return out, nil
}

func (l *Log) append(e Entry) (Entry, error) {
	if err := e.check(); err != nil {
		return Entry{}, l.refuse(err)
	}
	if err := l.settle(); err != nil {
		return Entry{}, err // a gap is still owed, and covers this entry too
	}
	stored, line, err := l.encode(e)
	if err != nil {
		return Entry{}, l.refuse(err)
	}
	if err := l.put(stored, line); err != nil {
		l.failed = true
		return Entry{}, err
	}
	return stored, nil // decoded from the line: no memory of the caller's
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
// latest status entry, or later entry carrying a new value, code or kind. If
// that entry wrote only a code or kind, NewValue is the value from before it. It
// reports false if no value was ever written.
func (l *Log) Last(level Level, id string) (Entry, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.values[objectKey{level, id}]
	if !ok {
		return Entry{}, false, nil
	}
	e, err := decode(r.line)
	e.NewValue = r.value
	return e, err == nil, err
}

// Has reports whether an object has any entry.
func (l *Log) Has(level Level, id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.history[objectKey{level, id}]) > 0
}

// release closes the log's file and gives up the lock.
func (l *Log) release() error {
	var err error
	if l.file != nil {
		err = l.file.Close()
	}
	return errors.Join(err, l.lock.Close())
}

// Close writes the gap for a lost entry if one is owed, closes the file and
// releases the lock. An error means the loss may not be marked in the file.
// Reads still work; appends return ErrClosed.
func (l *Log) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true
	err := l.settle()
	if err != nil {
		err = fmt.Errorf("statuslog: close: the gap for a lost entry was not written: %w", err)
	}
	return errors.Join(err, l.dropSink(), l.release())
}
