package statuslog

// Faults from outside the writer: a second opener, a file changed under an
// open log, damaged bytes, a failing disk and a clean close.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/dmz006/datawatch/internal/secfile"
)

func TestSecondOpenIsRefused(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path := logPath(t)
		a := mustOpen(t, path, key)
		mustAppend(t, a, status("a", "one"))
		whole := readRaw(t, path)
		// To a second opener a record still being written looks torn.
		writeRaw(t, path, append(slices.Clone(whole), 9, 0, 0))
		refused(t, path, key, ErrInUse)
		writeRaw(t, path, whole)
		mustAppend(t, a, status("a", "two"))
		if err := a.Close(); err != nil {
			t.Fatal(err)
		}
		b := mustOpen(t, path, key)
		if got := values(history(t, b, LevelTask, "a")); got != "one,two" {
			t.Fatalf("history = %q", got)
		}
	})
}

// replaceFile puts a new file holding data at path.
func replaceFile(t *testing.T, path string, data []byte) {
	t.Helper()
	writeRaw(t, path+".other", data)
	if err := os.Rename(path+".other", path); err != nil {
		t.Fatal(err)
	}
}

func TestFileChangedUnderOpenLogIsRefused(t *testing.T) {
	changes := map[string]func(t *testing.T, path string, full []byte){
		"replaced by a copy": func(t *testing.T, p string, full []byte) { replaceFile(t, p, full) },
		"deleted": func(t *testing.T, p string, _ []byte) {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
		},
		"emptied":   func(t *testing.T, p string, _ []byte) { writeRaw(t, p, nil) },
		"shortened": func(t *testing.T, p string, full []byte) { writeRaw(t, p, full[:len(full)-3]) },
		"grown": func(t *testing.T, p string, full []byte) {
			writeRaw(t, p, append(slices.Clone(full), "someone else's bytes"...))
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			eachMode(t, func(t *testing.T, key []byte) {
				path := logPath(t)
				l := mustOpen(t, path, key)
				mustAppend(t, l, status("a", "one"))
				change(t, path, readRaw(t, path))
				left, leftErr := os.ReadFile(path)
				for _, v := range []string{"two", "three"} {
					if _, err := l.Append(status("a", v)); !errors.Is(err, ErrDamaged) {
						t.Fatalf("append %s: error = %v, want damaged", v, err)
					}
				}
				if err := l.Close(); !errors.Is(err, ErrDamaged) {
					t.Fatalf("Close with an unwritten gap: error = %v, want damaged", err)
				}
				now, nowErr := os.ReadFile(path)
				if !bytes.Equal(left, now) || (leftErr == nil) != (nowErr == nil) {
					t.Fatalf("the changed file was touched: %d -> %d bytes", len(left), len(now))
				}
			})
		})
	}
}

// With no write handle open yet, only the file's identity tells another file of
// the same length apart.
func TestSameLengthReplacementIsRefused(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path, full, _ := threeEntries(t, key)
		l := mustOpen(t, path, key)
		replaceFile(t, path, full)
		if _, err := l.Append(status("a", "four")); !errors.Is(err, ErrDamaged) {
			t.Fatalf("append: error = %v, want damaged", err)
		}
		if !bytes.Equal(full, readRaw(t, path)) {
			t.Fatal("the replacement file was written to")
		}
	})
}

// afterWrite runs then once a record has been written.
type afterWrite struct {
	appender
	then func()
}

func (s afterWrite) write(rec []byte) error {
	err := s.appender.write(rec)
	s.then()
	return err
}

func TestFileReplacedDuringAppendIsReported(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path := logPath(t)
		l := mustOpen(t, path, key)
		mustAppend(t, l, status("a", "one"))
		before := readRaw(t, path)
		if err := l.dropSink(); err != nil {
			t.Fatal(err)
		}
		real := l.openSink
		l.openSink = func(p string) (appender, error) {
			s, err := real(p)
			return afterWrite{s, func() { replaceFile(t, path, before) }}, err
		}
		if _, err := l.Append(status("a", "two")); !errors.Is(err, ErrDamaged) {
			t.Fatalf("append: error = %v, want damaged", err)
		}
		if !bytes.Equal(before, readRaw(t, path)) {
			t.Fatal("the replacement file was changed")
		}
	})
}

// More bytes than the failed write could have left are someone else's.
func TestForeignBytesAfterAFailedAppendAreNotCut(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path := logPath(t)
		l := mustOpen(t, path, key)
		mustAppend(t, l, status("a", "one"))
		heal := breakDisk(l, path)
		if _, err := l.Append(status("a", "lost")); err == nil {
			t.Fatal("no error")
		}
		heal()
		grown := append(readRaw(t, path), bytes.Repeat([]byte("x"), 5000)...)
		writeRaw(t, path, grown)
		if _, err := l.Append(status("a", "two")); !errors.Is(err, ErrDamaged) {
			t.Fatalf("append: error = %v, want damaged", err)
		}
		if !bytes.Equal(grown, readRaw(t, path)) {
			t.Fatal("the foreign bytes were cut")
		}
	})
}

// fullDisk makes every write fail before a byte reaches the file.
func fullDisk(t *testing.T, l *Log) (heal func()) {
	t.Helper()
	if err := l.dropSink(); err != nil {
		t.Fatal(err)
	}
	real := l.openSink
	l.openSink = func(string) (appender, error) { return nil, syscall.ENOSPC }
	return func() { l.openSink = real }
}

func TestCloseWritesTheOwedGap(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path := logPath(t)
		l := mustOpen(t, path, key)
		mustAppend(t, l, status("a", "one"))
		heal := fullDisk(t, l)
		if _, err := l.Append(status("a", "lost")); err == nil {
			t.Fatal("no error")
		}
		heal()
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		wantGaps(t, mustOpen(t, path, key), CauseAppendFailed)
	})
}

func TestCloseReportsAGapItCannotWrite(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path := logPath(t)
		l := mustOpen(t, path, key)
		mustAppend(t, l, status("a", "one"))
		fullDisk(t, l)
		if _, err := l.Append(status("a", "lost")); err == nil {
			t.Fatal("no error")
		}
		if err := l.Close(); !errors.Is(err, syscall.ENOSPC) {
			t.Fatalf("Close error = %v, want the full disk", err)
		}
	})
}

func TestRefusedEntryMarksTheGapAtOnce(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path := logPath(t)
		l := mustOpen(t, path, key)
		mustAppend(t, l, status("a", "one"))
		bad := Entry{Type: TypeStatus, Level: "epic", ObjectID: "a"}
		for i := 0; i < 2; i++ { // one mark covers refusals in a row
			if _, err := l.Append(bad); !errors.Is(err, ErrInvalid) {
				t.Fatalf("error = %v", err)
			}
			wantGaps(t, l, CauseAppendFailed)
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		r := mustOpen(t, path, key)
		wantGaps(t, r, CauseAppendFailed)
		mustAppend(t, r, status("a", "two"))
		_, _ = r.Append(bad)
		wantGaps(t, r, CauseAppendFailed, CauseAppendFailed)
	})
}

func TestDamagedLengthBeforeReadableBlocksIsDamage(t *testing.T) {
	path := logPath(t)
	l := mustOpen(t, path, testKey)
	var ends []int
	for i := 0; i < 20; i++ {
		mustAppend(t, l, status("a", fmt.Sprint(i)))
		ends = append(ends, len(readRaw(t, path)))
	}
	_ = l.Close()
	b := readRaw(t, path)
	binary.LittleEndian.PutUint32(b[ends[0]:], 4000) // now points past the end
	writeRaw(t, path, b[:len(b)-3])                  // and the tail is torn
	refused(t, path, testKey, ErrDamaged)
}

// gapDropped is the byte count in the only gap of l.
func gapDropped(t *testing.T, l *Log) int {
	t.Helper()
	var d GapDetail
	if err := json.Unmarshal(wantGaps(t, l, CauseTornTail)[0].Detail, &d); err != nil {
		t.Fatal(err)
	}
	return d.DroppedBytes
}

func TestDroppedBytesAreKeptBesideTheLog(t *testing.T) {
	check := func(t *testing.T, key []byte, damage func(full []byte, ends []int) []byte) {
		path, full, ends := threeEntries(t, key)
		bad := damage(slices.Clone(full), ends)
		writeRaw(t, path, bad)
		l := mustOpen(t, path, key)
		dropped := bad[ends[1]:]
		if n := gapDropped(t, l); n != len(dropped) {
			t.Fatalf("DroppedBytes = %d, want %d", n, len(dropped))
		}
		kept := droppedPath(path, int64(ends[1]), dropped)
		if !bytes.Equal(readRaw(t, kept), dropped) {
			t.Fatal("the kept bytes differ from the dropped ones")
		}
		if fi, err := os.Stat(kept); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("kept file mode: %v, %v", fi, err)
		}
	}
	eachMode(t, func(t *testing.T, key []byte) {
		check(t, key, func(full []byte, _ []int) []byte { return full[:len(full)-3] })
	})
	t.Run("damaged last length", func(t *testing.T) {
		check(t, testKey, func(full []byte, ends []int) []byte {
			binary.LittleEndian.PutUint32(full[ends[1]:], 4000)
			return full
		})
	})
	t.Run("damaged last newline", func(t *testing.T) {
		check(t, nil, func(full []byte, _ []int) []byte {
			full[len(full)-1] ^= 1
			return full
		})
	})
}

func TestNothingIsCutIfItCannotBeKept(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path, full, ends := threeEntries(t, key)
		torn := full[:len(full)-3]
		writeRaw(t, path, torn)
		// A folder where the kept file belongs: it cannot be written.
		if err := os.Mkdir(droppedPath(path, int64(ends[1]), torn[ends[1]:]), 0o700); err != nil {
			t.Fatal(err)
		}
		l, err := Open(path, key)
		if err == nil {
			_ = l.Close()
			t.Fatal("Open cut bytes it could not keep")
		}
		if !bytes.Equal(torn, readRaw(t, path)) {
			t.Fatal("the file was changed")
		}
	})
}

func TestWrongKeyIsRefusedBeforeAnyEntry(t *testing.T) {
	wrong := bytes.Repeat([]byte{9}, 32)
	path := logPath(t)
	if err := mustOpen(t, path, testKey).Close(); err != nil {
		t.Fatal(err)
	}
	refused(t, path, wrong, ErrDamaged)
	l := mustOpen(t, path, testKey)
	mustAppend(t, l, status("a", "one"))
	_ = l.Close()
	full := readRaw(t, path)
	writeRaw(t, path, full[:len(full)-3]) // only a torn first entry
	refused(t, path, wrong, ErrDamaged)
	wantGaps(t, mustOpen(t, path, testKey), CauseTornTail)
}

// A plain log has no seal to show damage: each line carries a checksum.
func TestEveryChangedByteIsReported(t *testing.T) {
	path, full, _ := threeEntries(t, nil)
	orig := mustOpen(t, path, nil)
	want := history(t, orig, LevelTask, "a")
	_ = orig.Close()
	for _, bit := range []byte{1, 0x20} {
		for i := range full {
			bad := slices.Clone(full)
			bad[i] ^= bit
			writeRaw(t, path, bad)
			l, err := Open(path, nil)
			if err != nil {
				if !errors.Is(err, ErrDamaged) || !bytes.Equal(bad, readRaw(t, path)) {
					t.Fatalf("byte %d xor %#x: error %v, or the file changed", i, bit, err)
				}
				continue
			}
			got := history(t, l, LevelTask, "a")
			gaps := history(t, l, "", "")
			_ = l.Close()
			// Only a torn last line may open, marked, with the rest as it was.
			if len(gaps) != 1 || len(got) != 2 || fmt.Sprint(got) != fmt.Sprint(want[:2]) {
				t.Fatalf("byte %d xor %#x near %q opened silently changed: %d entries, %d gaps",
					i, bit, full[max(0, i-12):min(len(full), i+6)], len(got), len(gaps))
			}
		}
	}
}

func TestInvalidTextIsRefused(t *testing.T) {
	const bad = "a\xff"
	set := map[string]func(*Entry){
		"object id":    func(e *Entry) { e.ObjectID = bad },
		"title":        func(e *Entry) { e.Title = "caf\xc3" },
		"old value":    func(e *Entry) { e.OldValue = bad },
		"new value":    func(e *Entry) { e.NewValue = bad },
		"code":         func(e *Entry) { e.Code = bad },
		"kind":         func(e *Entry) { e.Kind = bad },
		"path":         func(e *Entry) { e.Path = bad },
		"step":         func(e *Entry) { e.Step = bad },
		"fork":         func(e *Entry) { e.Fork = bad },
		"mover":        func(e *Entry) { e.Mover = bad },
		"reason code":  func(e *Entry) { e.ReasonCode = bad },
		"actor":        func(e *Entry) { e.Actor = bad },
		"caller type":  func(e *Entry) { e.CallerType = bad },
		"session id":   func(e *Entry) { e.SessionID = bad },
		"parent id":    func(e *Entry) { e.Parents = []Parent{{Level: LevelPlan, ID: bad}} },
		"parent title": func(e *Entry) { e.Parents = []Parent{{Level: LevelPlan, ID: "p", Title: bad}} },
		"detail":       func(e *Entry) { e.Detail = json.RawMessage("\"a\xff\"") },
	}
	l := mustOpen(t, logPath(t), nil)
	for name, f := range set {
		e := status("a", "v")
		f(&e)
		if _, err := l.Append(e); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid %s: error = %v, want invalid", name, err)
		}
	}
	if got := history(t, l, LevelTask, "a"); len(got) != 0 {
		t.Errorf("%d refused entries were stored", len(got))
	}
}

func TestGapStartIsUnknown(t *testing.T) {
	path, full, _ := threeEntries(t, nil)
	writeRaw(t, path, full[:len(full)-3])
	g := wantGaps(t, mustOpen(t, path, nil), CauseTornTail)[0]
	if at, known := g.Start(); known || !at.IsZero() {
		t.Fatalf("gap start = %v, %v; want unknown", at, known)
	}
}

func TestLastKeepsTheValueAcrossCodeAndKind(t *testing.T) {
	path := logPath(t)
	l := mustOpen(t, path, nil)
	mustAppend(t, l, status("a", "running"))
	check := func(l *Log, value, code, kind string) {
		t.Helper()
		v, ok, err := l.Last(LevelTask, "a")
		if err != nil || !ok || v.NewValue != value || v.Code != code || v.Kind != kind {
			t.Fatalf("Last = %q code %q kind %q (%v %v), want %q %q %q",
				v.NewValue, v.Code, v.Kind, ok, err, value, code, kind)
		}
	}
	mustAppend(t, l, Entry{Type: TypeMoved, Level: LevelTask, ObjectID: "a", Code: "c"})
	check(l, "running", "c", "")
	mustAppend(t, l, Entry{Type: TypeStatus, Level: LevelTask, ObjectID: "a", Kind: "k"})
	check(l, "running", "", "k")
	if h := history(t, l, LevelTask, "a"); values(h) != "running,," {
		t.Fatalf("history was rewritten: %q", values(h))
	}
	_ = l.Close()
	r := mustOpen(t, path, nil)
	check(r, "running", "", "k")
	// A status with nothing in it is an unknown value, and stays blank.
	mustAppend(t, r, Entry{Type: TypeStatus, Level: LevelTask, ObjectID: "a"})
	check(r, "", "", "")
	// With no earlier value there is none to keep.
	mustAppend(t, r, Entry{Type: TypeMoved, Level: LevelTask, ObjectID: "b", Code: "c"})
	if v, _, _ := r.Last(LevelTask, "b"); v.NewValue != "" {
		t.Fatalf("a value was invented: %q", v.NewValue)
	}
}

// Turning encryption on or off with secfile's own writer and reader, a whole
// file at a time, must give a log that opens.
func TestWholeFileConversionOpens(t *testing.T) {
	plain := logPath(t)
	l := mustOpen(t, plain, nil)
	for i := 0; i < 40; i++ {
		mustAppend(t, l, status("a", fmt.Sprint(i)))
	}
	_ = l.Close()
	data := readRaw(t, plain)
	if len(data) <= 4096 {
		t.Fatalf("test log is too small: %d bytes", len(data))
	}
	sealed := logPath(t)
	w, err := secfile.NewEncryptedLogWriter(sealed, testKey)
	if err != nil {
		t.Fatal(err)
	}
	_, werr := w.Write(data)
	if err := errors.Join(werr, w.Close()); err != nil {
		t.Fatal(err)
	}
	s := mustOpen(t, sealed, testKey)
	mustAppend(t, s, status("a", "40"))
	_ = s.Close()
	s = mustOpen(t, sealed, testKey)
	if n := len(history(t, s, LevelTask, "a")); n != 41 || len(history(t, s, "", "")) != 0 {
		t.Fatalf("converted log: %d entries", n)
	}
	_ = s.Close()

	// And back, from a log that was sealed from the start.
	born := logPath(t)
	b := mustOpen(t, born, testKey)
	mustAppend(t, b, status("a", strings.Repeat("v", 9000)))
	_ = b.Close()
	r, err := secfile.NewEncryptedLogReader(born, testKey)
	if err != nil {
		t.Fatal(err)
	}
	text, rerr := r.ReadAll()
	if err := errors.Join(rerr, r.Close()); err != nil {
		t.Fatal(err)
	}
	back := logPath(t)
	writeRaw(t, back, text)
	if n := len(history(t, mustOpen(t, back, nil), LevelTask, "a")); n != 1 {
		t.Fatalf("unsealed log: %d entries", n)
	}
}

func TestExactlyTheEightLevels(t *testing.T) {
	want := []Level{"project", "plan", "automation", "member", "automaton", "story", "task", "session"}
	if !slices.Equal(levels, want) {
		t.Fatalf("levels = %v, want %v", levels, want)
	}
	l := mustOpen(t, logPath(t), nil)
	for _, lv := range want {
		e := status("a", "v")
		e.Level = lv
		e.Parents = []Parent{{Level: lv, ID: "p"}}
		if _, err := l.Append(e); err != nil {
			t.Errorf("level %q refused: %v", lv, err)
		}
	}
	for _, lv := range []Level{"epic", "epic2", "release", "sprint", "tasks", "Task", "automata"} {
		e := status("a", "v")
		e.Level = lv
		if _, err := l.Append(e); !errors.Is(err, ErrInvalid) {
			t.Errorf("level %q: error = %v, want invalid", lv, err)
		}
	}
}

// secfile's writer empties a file with another header, so the log looks
// first.
func TestAppendNeverEmptiesAFileWithAnotherHeader(t *testing.T) {
	path := logPath(t)
	l := mustOpen(t, path, testKey)
	f, err := os.OpenFile(path, os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, werr := f.WriteAt([]byte("NOTALOG"), 0) // same file, same size
	if err := errors.Join(werr, f.Close()); err != nil {
		t.Fatal(err)
	}
	damaged := readRaw(t, path)
	if _, err := l.Append(status("a", "one")); !errors.Is(err, ErrDamaged) {
		t.Fatalf("append: error = %v, want damaged", err)
	}
	if !bytes.Equal(damaged, readRaw(t, path)) {
		t.Fatalf("the file was rewritten: %d -> %d bytes", len(damaged), len(readRaw(t, path)))
	}
}

func TestRepairLeavesTheOldFileWhole(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path, full, _ := threeEntries(t, key)
		torn := full[:len(full)-3]
		writeRaw(t, path, torn)
		old, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer old.Close() //nolint:errcheck // read only
		_ = mustOpen(t, path, key).Close()
		// A repair by rename never writes into the old file, so a stop part
		// way cannot leave it half repaired.
		got, err := io.ReadAll(old)
		if err != nil || !bytes.Equal(got, torn) {
			t.Fatalf("the old file was rewritten in place (%v)", err)
		}
	})
}

func TestAppendReportsAFailedSync(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		l := mustOpen(t, logPath(t), key)
		mustAppend(t, l, status("a", "one"))
		real := syncFile
		defer func() { syncFile = real }()
		failed := errors.New("injected: sync failed")
		syncFile = func(*os.File) error { return failed }
		if _, err := l.Append(status("a", "lost")); !errors.Is(err, failed) {
			t.Fatalf("append error = %v, want the failed sync", err)
		}
		syncFile = real
		mustAppend(t, l, status("a", "two"))
		wantGaps(t, l, CauseAppendFailed)
		if got := values(history(t, l, LevelTask, "a")); got != "one,two" {
			t.Fatalf("history = %q", got)
		}
	})
}

func TestCallerMayReuseTheKeyBuffer(t *testing.T) {
	path := logPath(t)
	key := slices.Clone(testKey)
	l := mustOpen(t, path, key)
	clear(key)
	mustAppend(t, l, status("a", "one"))
	_ = l.Close()
	if got := values(history(t, mustOpen(t, path, testKey), LevelTask, "a")); got != "one" {
		t.Fatalf("history = %q", got)
	}
}
