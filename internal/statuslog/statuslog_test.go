package statuslog

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var testKey = bytes.Repeat([]byte{7}, 32)

// eachMode runs f once for a plain text log and once for a sealed one.
func eachMode(t *testing.T, f func(t *testing.T, key []byte)) {
	t.Helper()
	t.Run("plain", func(t *testing.T) { f(t, nil) })
	t.Run("sealed", func(t *testing.T) { f(t, testKey) })
}

func logPath(t *testing.T) string { return filepath.Join(t.TempDir(), "status.log") }

func mustOpen(t *testing.T, path string, key []byte) *Log {
	t.Helper()
	l, err := Open(path, key)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func status(id, value string) Entry {
	return Entry{Type: TypeStatus, Level: LevelTask, ObjectID: id, Title: "title of " + id, NewValue: value}
}

func mustAppend(t *testing.T, l *Log, e Entry) Entry {
	t.Helper()
	got, err := l.Append(e)
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	return got
}

func history(t *testing.T, l *Log, level Level, id string) []Entry {
	t.Helper()
	h, err := l.History(level, id, 0, 0)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	return h
}

func values(es []Entry) string {
	var v []string
	for _, e := range es {
		v = append(v, e.NewValue)
	}
	return strings.Join(v, ",")
}

func readRaw(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeRaw(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// wantGaps checks the log-wide entries are exactly gaps with these causes.
func wantGaps(t *testing.T, l *Log, causes ...string) []Entry {
	t.Helper()
	g := history(t, l, "", "")
	if len(g) != len(causes) {
		t.Fatalf("got %d log-wide entries, want %d gaps: %+v", len(g), len(causes), g)
	}
	for i, e := range g {
		var d GapDetail
		if e.Type != TypeGap || json.Unmarshal(e.Detail, &d) != nil || d.Cause != causes[i] {
			t.Fatalf("entry %d = %s %s, want gap %q", i, e.Type, e.Detail, causes[i])
		}
	}
	return g
}

// Every cut point inside the last record must keep the earlier entries,
// including a record long enough to span several sealed blocks.
func TestTornTailKeepsEarlierEntries(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		for _, size := range []int{10, 9000} {
			path := logPath(t)
			l := mustOpen(t, path, key)
			mustAppend(t, l, status("a", "one"))
			mustAppend(t, l, status("a", "two"))
			before := len(readRaw(t, path))
			last := status("a", "three")
			last.Title = strings.Repeat("x", size)
			mustAppend(t, l, last)
			if got := values(history(t, l, LevelTask, "a")); got != "one,two,three" {
				t.Fatalf("before the tear: history = %q, want one,two,three", got)
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			full := readRaw(t, path)
			step := 1
			if size > 100 {
				step = 97
			}
			cuts := []int{len(full) - 1}
			for c := before + 1; c < len(full); c += step {
				cuts = append(cuts, c)
			}
			for _, cut := range cuts {
				writeRaw(t, path, full[:cut])
				r := mustOpen(t, path, key)
				if got := values(history(t, r, LevelTask, "a")); got != "one,two" {
					t.Fatalf("size %d cut %d: history = %q, want one,two", size, cut, got)
				}
				g := wantGaps(t, r, CauseTornTail)
				if g[0].Seq != 3 {
					t.Fatalf("cut %d: gap seq = %d, want 3", cut, g[0].Seq)
				}
				mustAppend(t, r, status("a", "four"))
				_ = r.Close()
				again := mustOpen(t, path, key)
				if got := values(history(t, again, LevelTask, "a")); got != "one,two,four" {
					t.Fatalf("cut %d: after reopen = %q", cut, got)
				}
				wantGaps(t, again, CauseTornTail)
				_ = again.Close()
			}
		}
	})
}

func TestZeroFilledAndTornHeaderTails(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path := logPath(t)
		l := mustOpen(t, path, key)
		mustAppend(t, l, status("a", "one"))
		_ = l.Close()
		writeRaw(t, path, append(readRaw(t, path), make([]byte, 600)...))
		r := mustOpen(t, path, key)
		if got := values(history(t, r, LevelTask, "a")); got != "one" {
			t.Fatalf("history = %q", got)
		}
		wantGaps(t, r, CauseTornTail)
	})
	// A sealed file cut inside its header holds no entry.
	path := logPath(t)
	writeRaw(t, path, []byte("DWLO"))
	l := mustOpen(t, path, testKey)
	wantGaps(t, l, CauseTornTail)
}

// failingSink leaves the start of a write in the file, then fails: half a
// line, or for a sealed log a block length and part of the block.
type failingSink struct {
	path   string
	sealed bool
}

func (s failingSink) write(rec []byte) error {
	part := rec[:len(rec)/2]
	if s.sealed {
		part = binary.LittleEndian.AppendUint32(nil, uint32(len(rec)+blockOverhead))
		part = append(part, bytes.Repeat([]byte{0xAB}, len(rec)/2)...)
	}
	f, err := os.OpenFile(s.path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(part)
	return errors.Join(errors.New("injected: disk full"), werr, f.Close())
}

func (s failingSink) close() error { return nil }

// breakDisk makes every later append fail until the returned func is called.
func breakDisk(l *Log, path string) (heal func()) {
	real := l.openSink
	if l.sink != nil {
		_ = l.sink.close()
	}
	sealed := l.key != nil
	l.sink = failingSink{path, sealed}
	l.openSink = func(p string) (appender, error) { return failingSink{p, sealed}, nil }
	return func() { l.openSink = real }
}

func TestFailedAppendLeavesGapMark(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path := logPath(t)
		l := mustOpen(t, path, key)
		mustAppend(t, l, status("a", "one"))
		heal := breakDisk(l, path)
		for i := 0; i < 3; i++ { // the first try and two failed retries
			if _, err := l.Append(status("a", "lost")); err == nil {
				t.Fatal("append on a broken disk returned no error")
			}
		}
		if got := values(history(t, l, LevelTask, "a")); got != "one" {
			t.Fatalf("failed append is visible: %q", got)
		}
		heal()
		two := mustAppend(t, l, status("a", "two"))
		g := wantGaps(t, l, CauseAppendFailed)
		if g[0].Seq != 2 || two.Seq != 3 {
			t.Fatalf("gap seq %d, entry seq %d, want 2 and 3", g[0].Seq, two.Seq)
		}
		mustAppend(t, l, status("a", "three"))
		_ = l.Close()
		r := mustOpen(t, path, key)
		if got := values(history(t, r, LevelTask, "a")); got != "one,two,three" {
			t.Fatalf("after reopen = %q", got)
		}
		wantGaps(t, r, CauseAppendFailed)
	})
}

// A process that stops while the disk is still broken leaves the half record
// behind, and the next open records the loss.
func TestFailedAppendThenRestartLeavesGapMark(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path := logPath(t)
		l := mustOpen(t, path, key)
		mustAppend(t, l, status("a", "one"))
		breakDisk(l, path)
		if _, err := l.Append(status("a", "lost")); err == nil {
			t.Fatal("no error")
		}
		_ = l.Close()
		r := mustOpen(t, path, key)
		wantGaps(t, r, CauseTornTail)
	})
}

func TestRejectedEntryLeavesGapMark(t *testing.T) {
	l := mustOpen(t, logPath(t), nil)
	bad := []Entry{
		{},
		{Type: "nonsense", Level: LevelTask, ObjectID: "a"},
		{Type: TypeStatus},
		{Type: TypeStatus, Level: "epic", ObjectID: "a"},
		{Type: TypeStatus, Level: LevelTask},
		{Type: TypeMark, ObjectID: "a", Detail: json.RawMessage(`{"mark":"pause_on"}`)},
		{Type: TypeMark},
		{Type: TypeMark, Detail: json.RawMessage(`{"mark":"coffee"}`)},
		{Type: TypeReset, Level: LevelTask, ObjectID: "a", Detail: json.RawMessage(`{"from":`)},
		{Type: TypeStatus, Level: LevelTask, ObjectID: "a", Parents: []Parent{{Level: "epic", ID: "p"}}},
		{Type: TypeStatus, Level: LevelTask, ObjectID: "a", Parents: []Parent{{Level: LevelStory}}},
	}
	for i, e := range bad {
		if _, err := l.Append(e); err == nil {
			t.Fatalf("bad entry %d was accepted", i)
		}
	}
	mustAppend(t, l, status("a", "one"))
	wantGaps(t, l, CauseAppendFailed)
}

func TestSequenceContinuesAfterReopen(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path := logPath(t)
		var want uint64
		for round := 0; round < 3; round++ {
			l := mustOpen(t, path, key)
			for i := 0; i < 3; i++ {
				want++
				e := status("a", "v")
				e.Seq, e.Time = 999, time.Unix(1, 0) // the log sets both
				got := mustAppend(t, l, e)
				if got.Seq != want || time.Since(got.Time) > time.Minute {
					t.Fatalf("seq %d time %v, want seq %d and now", got.Seq, got.Time, want)
				}
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestAllFieldsPagingAndLastValue(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path := logPath(t)
		l := mustOpen(t, path, key)
		full := Entry{
			Type: TypeStatus, Level: LevelTask, ObjectID: "a", Title: "t",
			Parents:  []Parent{{Level: LevelStory, ID: "s", Title: "st"}},
			OldValue: "old", NewValue: "new", Code: "c", Kind: "k",
			Path: "p", Step: "2", Fork: "f", Mover: "m", ReasonCode: "r",
			Actor: "who", CallerType: "ct", Attempt: 3, SessionID: "sid",
			Detail: json.RawMessage(`{"from":"x"}`),
		}
		first := mustAppend(t, l, full)
		full.Seq, full.Time = first.Seq, first.Time
		full.Parents[0].Title = "changed by the caller"
		full.Detail[2] = 'F'
		got := history(t, l, LevelTask, "a")[0]
		want := full
		want.Parents = []Parent{{Level: LevelStory, ID: "s", Title: "st"}}
		want.Detail = json.RawMessage(`{"from":"x"}`)
		if !got.Time.Equal(want.Time) {
			t.Fatalf("time %v != %v", got.Time, want.Time)
		}
		got.Time = want.Time
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got  %+v\nwant %+v", got, want)
		}
		// The same id at another level is another object.
		other := status("a", "other")
		other.Level = LevelStory
		mustAppend(t, l, other)
		mustAppend(t, l, status("a", "second"))
		// An entry with no value keeps the last value.
		mustAppend(t, l, Entry{Type: TypeMoved, Level: LevelTask, ObjectID: "a"})
		mustAppend(t, l, Entry{Type: TypeMark, Detail: json.RawMessage(`{"mark":"daemon_stop"}`)})
		mustAppend(t, l, Entry{Type: TypeCreated, Level: LevelPlan, ObjectID: "bare"})

		check := func(l *Log) {
			page, err := l.History(LevelTask, "a", 0, 2)
			if err != nil || len(page) != 2 || page[0].Seq != 1 || page[1].Seq != 3 {
				t.Fatalf("page 1 = %+v, %v", page, err)
			}
			page, err = l.History(LevelTask, "a", page[1].Seq, 2)
			if err != nil || len(page) != 1 || page[0].Seq != 4 {
				t.Fatalf("page 2 = %+v, %v", page, err)
			}
			if page, err = l.History(LevelTask, "a", 4, 2); err != nil || len(page) != 0 {
				t.Fatalf("page 3 = %+v, %v", page, err)
			}
			v, ok, err := l.Last(LevelTask, "a")
			if err != nil || !ok || v.NewValue != "second" {
				t.Fatalf("Last = %+v %v %v", v, ok, err)
			}
			if _, ok, _ := l.Last(LevelPlan, "bare"); ok {
				t.Fatal("an object never given a value has a last value")
			}
			if !l.Has(LevelPlan, "bare") || l.Has(LevelTask, "bare") || l.Has(LevelTask, "nobody") {
				t.Fatal("Has is wrong")
			}
		}
		check(l)
		_ = l.Close()
		check(mustOpen(t, path, key))
	})
}

func TestBaselineStartIsUnknown(t *testing.T) {
	l := mustOpen(t, logPath(t), nil)
	b := mustAppend(t, l, Entry{Type: TypeBaseline, Level: LevelTask, ObjectID: "a", NewValue: "running"})
	if at, known := b.Start(); known || !at.IsZero() {
		t.Fatalf("baseline start = %v, %v; want unknown", at, known)
	}
	s := mustAppend(t, l, status("a", "done"))
	if at, known := s.Start(); !known || !at.Equal(s.Time) {
		t.Fatalf("status start = %v, %v", at, known)
	}
}

func TestSealedFileHoldsNoPlaintext(t *testing.T) {
	path := logPath(t)
	l := mustOpen(t, path, testKey)
	secrets := []string{"SECRET-TITLE", "SECRET-ID", "SECRET-REASON", "SECRET-PARENT", "SECRET-DETAIL"}
	e := Entry{
		Type: TypeStatus, Level: LevelTask, ObjectID: "SECRET-ID", Title: "SECRET-TITLE" + strings.Repeat("y", 6000),
		ReasonCode: "SECRET-REASON", Parents: []Parent{{Level: LevelPlan, ID: "SECRET-PARENT"}},
		Detail: json.RawMessage(`{"why":"SECRET-DETAIL"}`),
	}
	mustAppend(t, l, e)
	check := func() {
		t.Helper()
		entries, err := os.ReadDir(filepath.Dir(path))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range entries { // the log and any file left beside it
			raw := readRaw(t, filepath.Join(filepath.Dir(path), f.Name()))
			for _, s := range secrets {
				if bytes.Contains(raw, []byte(s)) {
					t.Fatalf("%s holds %q in plain text", f.Name(), s)
				}
			}
		}
	}
	check()
	_ = l.Close()
	writeRaw(t, path, append(readRaw(t, path), 50, 0, 0, 0, 1, 2)) // force a repair
	r := mustOpen(t, path, testKey)
	check()
	if len(history(t, r, LevelTask, "SECRET-ID")) != 1 {
		t.Fatal("sealed entry not readable with the key")
	}
	// Without a key the same entry is plain text.
	plain := logPath(t)
	mustAppend(t, mustOpen(t, plain, nil), e)
	if !bytes.Contains(readRaw(t, plain), []byte("SECRET-TITLE")) {
		t.Fatal("plain log is not plain text")
	}
}

// refused asserts Open fails with want and leaves the file exactly as it was.
func refused(t *testing.T, path string, key []byte, want error) {
	t.Helper()
	before := readRaw(t, path)
	l, err := Open(path, key)
	if err == nil {
		_ = l.Close()
	}
	if !errors.Is(err, want) {
		t.Fatalf("Open error = %v, want %v", err, want)
	}
	if !bytes.Equal(before, readRaw(t, path)) {
		t.Fatal("a refused open changed the file")
	}
}

func threeEntries(t *testing.T, key []byte) (path string, full []byte, ends []int) {
	t.Helper()
	path = logPath(t)
	l := mustOpen(t, path, key)
	for _, v := range []string{"one", "two", "three"} {
		mustAppend(t, l, status("a", v))
		ends = append(ends, len(readRaw(t, path)))
	}
	_ = l.Close()
	return path, readRaw(t, path), ends
}

func TestMiddleDamageIsReported(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path, full, ends := threeEntries(t, key)
		clone := func() []byte { return append([]byte(nil), full...) }

		flipped := clone()
		if key == nil {
			flipped[ends[0]] = '#' // first byte of the second record
		} else {
			flipped[ends[0]+40] ^= 1 // inside the second block
		}
		writeRaw(t, path, flipped)
		refused(t, path, key, ErrDamaged)

		// A whole record taken out of the middle.
		writeRaw(t, path, append(clone()[:ends[0]], full[ends[1]:]...))
		refused(t, path, key, ErrDamaged)

		// Damage in the middle together with a torn tail.
		writeRaw(t, path, flipped[:len(flipped)-3])
		refused(t, path, key, ErrDamaged)

		if key != nil {
			// A block length that now runs past the end must not pass for a
			// torn tail and drop the entries after it. Nor must nonsense.
			for _, n := range []uint32{3000, 1 << 20, 3} {
				bad := clone()
				binary.LittleEndian.PutUint32(bad[ends[0]:], n)
				writeRaw(t, path, bad)
				refused(t, path, key, ErrDamaged)
			}
		}
	})
}

func TestKeyMismatchNeverChangesTheFile(t *testing.T) {
	sealed, full, _ := threeEntries(t, testKey)
	refused(t, sealed, nil, ErrSealing)
	wrong := bytes.Repeat([]byte{9}, 32)
	refused(t, sealed, wrong, ErrDamaged)
	writeRaw(t, sealed, full[:len(full)-3])
	refused(t, sealed, wrong, ErrDamaged)
	refused(t, sealed, []byte("short"), ErrSealing)
	refused(t, sealed, []byte{}, ErrSealing)
	plain, _, _ := threeEntries(t, nil)
	refused(t, plain, testKey, ErrSealing) // encryption turned on later
}

func TestFileModeAndClose(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path := logPath(t)
		writeRaw(t, path, nil)
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		l := mustOpen(t, path, key)
		check := func() {
			t.Helper()
			fi, err := os.Stat(path)
			if err != nil || fi.Mode().Perm() != 0o600 {
				t.Fatalf("mode = %v, %v", fi.Mode(), err)
			}
		}
		check()
		mustAppend(t, l, status("a", "one"))
		check()
		_ = l.Close()
		writeRaw(t, path, append(readRaw(t, path), 1, 2, 3))
		l = mustOpen(t, path, key)
		check()
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := l.Append(status("a", "late")); !errors.Is(err, ErrClosed) {
			t.Fatalf("append after close = %v", err)
		}
	})
}

func TestConcurrentUse(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path := logPath(t)
		l := mustOpen(t, path, key)
		var wg sync.WaitGroup
		for w := 0; w < 4; w++ {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				for i := 0; i < 15; i++ {
					if _, err := l.Append(status(id, strconv.Itoa(i))); err != nil {
						t.Error(err)
					}
					if _, err := l.History(LevelTask, id, 0, 5); err != nil {
						t.Error(err)
					}
					_, _, _ = l.Last(LevelTask, id)
					l.Has(LevelTask, id)
				}
			}(strconv.Itoa(w))
		}
		wg.Wait()
		_ = l.Close()
		r := mustOpen(t, path, key) // open checks the sequence has no hole
		for w := 0; w < 4; w++ {
			if n := len(history(t, r, LevelTask, strconv.Itoa(w))); n != 15 {
				t.Fatalf("worker %d has %d entries", w, n)
			}
		}
	})
}

const (
	childEnv    = "STATUSLOG_KILL_CHILD"
	childMax    = 400 // the child never appends more than this
	childRounds = 4
)

// childTitle makes records large enough to take several writes when sealed.
func childTitle(seq uint64) string { return strings.Repeat(fmt.Sprintf("<%d>", seq), 4000) }

// TestKillChild is the process TestKillDuringAppend kills.
func TestKillChild(t *testing.T) {
	spec := os.Getenv(childEnv)
	if spec == "" {
		t.Skip("run only as the child of TestKillDuringAppend")
	}
	mode, path, _ := strings.Cut(spec, ":")
	var key []byte
	if mode == "sealed" {
		key = testKey
	}
	l := mustOpen(t, path, key)
	next := uint64(1)
	if h := history(t, l, LevelTask, "k"); len(h) > 0 {
		next = h[len(h)-1].Seq + 1
	}
	next += uint64(len(history(t, l, "", "")))
	for i := 0; i < childMax; i++ {
		e := status("k", "v")
		e.Title = childTitle(next)
		got := mustAppend(t, l, e)
		fmt.Printf("ack %d\n", got.Seq)
		next = got.Seq + 1
	}
}

func TestKillDuringAppend(t *testing.T) {
	eachMode(t, func(t *testing.T, key []byte) {
		path := logPath(t)
		mode := "plain"
		if key != nil {
			mode = "sealed"
		}
		var acked []uint64
		for round := 0; round < childRounds; round++ {
			func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestKillChild$", "-test.v", "-test.timeout=25s")
				cmd.Env = append(os.Environ(), childEnv+"="+mode+":"+path)
				out, err := cmd.StdoutPipe()
				if err != nil {
					t.Fatal(err)
				}
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
				sc := bufio.NewScanner(out)
				want, seen := 3+round*5, 0
				var transcript []string
				for seen < want && sc.Scan() {
					transcript = append(transcript, sc.Text())
					if n, ok := strings.CutPrefix(sc.Text(), "ack "); ok {
						seq, err := strconv.ParseUint(n, 10, 64)
						if err != nil {
							t.Fatal(err)
						}
						acked = append(acked, seq)
						seen++
					}
				}
				if seen < want {
					t.Fatalf("child ended after %d acks:\n%s", seen, strings.Join(transcript, "\n"))
				}
				if err := cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				_, _ = io.Copy(io.Discard, out)
			}()
			l := mustOpen(t, path, key) // fails on damage or a hole in the sequence
			have := map[uint64]bool{}
			for _, e := range history(t, l, LevelTask, "k") {
				if e.Title != childTitle(e.Seq) {
					t.Fatalf("round %d: entry %d is not intact", round, e.Seq)
				}
				have[e.Seq] = true
			}
			for _, seq := range acked {
				if !have[seq] {
					t.Fatalf("round %d: acknowledged entry %d is lost", round, seq)
				}
			}
			_ = l.Close()
		}
	})
}
