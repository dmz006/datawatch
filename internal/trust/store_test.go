package trust

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/secfile"
)

var testKey = bytes.Repeat([]byte("k"), 32)

func testPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "delivery", "trust.rec")
}

func mustSet(t *testing.T, s *Store, project string, kind Kind, level Level, actor, reason string) {
	t.Helper()
	if err := s.Set(project, kind, level, actor, reason); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

const plainLand = `{"projects":{"alpha":{"land":{"level":"act","history":[]}}}}`

// Source: docs/datawatch-definitions.md, "Trust levels": every kind in every project starts at `record_only`
func TestTrustLevelDefaultIsRecordOnly(t *testing.T) {
	path := testPath(t)
	s := Open(path, nil, false, nil)
	if err := s.Fault(); err != nil {
		t.Fatalf("a missing file is not a fault: %v", err)
	}
	kinds := []Kind{StartWork, RetryOrReset, Hold, Land, Release, RemoveWorkArea, CloseRecord, OpenPaidLanes}
	if len(kinds) != 8 {
		t.Fatalf("kinds = %d", len(kinds))
	}
	for _, k := range kinds {
		if got := s.Level("alpha", k); got != RecordOnly {
			t.Errorf("%s = %q, want record_only", k, got)
		}
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reading wrote the file: %v", err)
	}
}

// Source: docs/datawatch-definitions.md, "Trust levels": a level is kept for each project and kind
func TestTrustLevelSetAndReload(t *testing.T) {
	kinds := map[Kind]string{
		StartWork: "start_work", RetryOrReset: "retry_or_reset", Hold: "hold", Land: "land",
		Release: "release", RemoveWorkArea: "remove_work_area", CloseRecord: "close_record", OpenPaidLanes: "open_paid_lanes",
	}
	for k, name := range kinds {
		if string(k) != name {
			t.Errorf("kind %q is stored as %q", name, k)
		}
		for level, stored := range map[Level]string{RecordOnly: "record_only", AskFirst: "ask_first", ActAndTell: "act_and_tell", Act: "act"} {
			if string(level) != stored {
				t.Fatalf("level %q is stored as %q", stored, level)
			}
			path := testPath(t)
			s := Open(path, nil, false, nil)
			mustSet(t, s, "alpha", k, level, "ana", "because")
			for when, got := range map[string]*Store{"at once": s, "after a reload": Open(path, nil, false, nil)} {
				if have := got.Level("alpha", k); have != level {
					t.Errorf("%s %s: %s = %q, want %q", name, stored, when, have, level)
				}
				if have := got.Level("beta", k); have != RecordOnly {
					t.Errorf("%s %s: another project %s = %q, want record_only", name, stored, when, have)
				}
				other := Hold
				if k == Hold {
					other = Land
				}
				if have := got.Level("alpha", other); have != RecordOnly {
					t.Errorf("%s %s: another kind %s = %q, want record_only", name, stored, when, have)
				}
			}
		}
	}
}

// Source: docs/datawatch-definitions.md, "Trust levels": a change keeps the earlier level with the time, the actor and the reason
func TestTrustLevelHistoryIsKept(t *testing.T) {
	path := testPath(t)
	s := Open(path, nil, false, nil)
	t1 := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	s.now = func() time.Time { return t1 }
	mustSet(t, s, "alpha", Land, ActAndTell, "ana", "ten right calls")
	s.now = func() time.Time { return t2.In(time.FixedZone("x", 3600)) }
	mustSet(t, s, "alpha", Land, AskFirst, "bo", "one wrong call")
	want := []Change{
		{From: RecordOnly, To: ActAndTell, At: t1, Actor: "ana", Reason: "ten right calls"},
		{From: ActAndTell, To: AskFirst, At: t2, Actor: "bo", Reason: "one wrong call"},
	}
	for when, got := range map[string]*Store{"at once": s, "after a reload": Open(path, nil, false, nil)} {
		if have := got.History("alpha", Land); !reflect.DeepEqual(have, want) {
			t.Errorf("%s: history = %+v, want %+v", when, have, want)
		}
		if have := got.History("alpha", Hold); len(have) != 0 {
			t.Errorf("%s: another kind has history %+v", when, have)
		}
	}
	mustSet(t, s, "alpha", Hold, Act, "ana", "same project, another kind")
	mustSet(t, s, "beta", Land, Act, "ana", "another project")
	if have := s.History("alpha", Land); !reflect.DeepEqual(have, want) {
		t.Fatalf("after changes elsewhere: history = %+v, want %+v", have, want)
	}
	if s.Level("alpha", Land) != AskFirst || s.Level("alpha", Hold) != Act || s.Level("beta", Land) != Act {
		t.Fatal("a change to one kind or project changed another")
	}
	got := s.History("alpha", Land)
	got[0].Actor = "someone else"
	if s.History("alpha", Land)[0].Actor != "ana" {
		t.Error("a caller changed the kept history")
	}
}

// Source: docs/datawatch-definitions.md, "Trust levels": an unknown kind, project or level, read as `record_only`
func TestTrustLevelUnknownReadsRecordOnly(t *testing.T) {
	path := testPath(t)
	content := []byte(`{"projects":{"alpha":{"land":{"level":"everything"},"made_up":{"level":"act"}},"":{"land":{"level":"act"}}}}`)
	writeFile(t, path, content)
	s := Open(path, nil, false, nil)
	if err := s.Fault(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, path), content) {
		t.Error("opening without a key rewrote the file")
	}
	for name, c := range map[string]struct {
		project string
		kind    Kind
	}{"unknown level": {"alpha", Land}, "unknown kind": {"alpha", "made_up"}, "unknown project": {"nobody", Land}, "no project": {"", Land}} {
		if got := s.Level(c.project, c.kind); got != RecordOnly {
			t.Errorf("%s = %q, want record_only", name, got)
		}
	}
	var none *Store
	if got := none.Level("alpha", Land); got != RecordOnly {
		t.Errorf("no store = %q, want record_only", got)
	}
}

// Source: docs/datawatch-definitions.md, "Trust levels": an unknown kind, project or level, read as `record_only`
func TestTrustLevelSetRefusesUnknownValues(t *testing.T) {
	path := testPath(t)
	s := Open(path, nil, false, nil)
	for name, c := range map[string]struct {
		project string
		kind    Kind
		level   Level
	}{"kind": {"alpha", "made_up", Act}, "level": {"alpha", Land, "everything"}, "project": {"", Land, Act}} {
		if err := s.Set(c.project, c.kind, c.level, "ana", "r"); !errors.Is(err, ErrUnknown) {
			t.Errorf("unknown %s: err = %v, want ErrUnknown", name, err)
		}
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused change wrote the file: %v", err)
	}
	var none *Store
	if err := none.Set("alpha", Land, Act, "ana", "r"); err == nil {
		t.Error("a change with no store was accepted")
	}
}

// Source: docs/datawatch-definitions.md, "Trust levels": a file that cannot be read is left as it is and no change is saved
func TestTrustLevelUnreadableReadsRecordOnly(t *testing.T) {
	sealedWith := func(t *testing.T, key []byte) []byte {
		t.Helper()
		data, err := secfile.Encrypt([]byte(plainLand), key)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for name, c := range map[string]struct {
		data  []byte
		key   []byte
		adopt bool
	}{
		"not json":                    {[]byte("{half"), nil, false},
		"sealed, no key":              {sealedWith(t, testKey), nil, false},
		"sealed with another key":     {sealedWith(t, bytes.Repeat([]byte("o"), 32)), testKey, false},
		"sealed with another, adopt":  {sealedWith(t, bytes.Repeat([]byte("o"), 32)), testKey, true},
		"plain on a secure install":   {[]byte(plainLand), testKey, false},
		"plain, damaged, while adopt": {[]byte("{half"), testKey, true},
	} {
		t.Run(name, func(t *testing.T) {
			path := testPath(t)
			writeFile(t, path, c.data)
			s := Open(path, c.key, c.adopt, nil)
			if s.Fault() == nil {
				t.Fatal("no fault reported")
			}
			if got := s.Level("alpha", Land); got != RecordOnly {
				t.Errorf("level = %q, want record_only", got)
			}
			if err := s.Set("alpha", Land, Act, "ana", "r"); err == nil {
				t.Error("a change was accepted over an unreadable file")
			}
			if !bytes.Equal(readFile(t, path), c.data) {
				t.Error("the unreadable file was changed")
			}
		})
	}
	t.Run("cannot be opened", func(t *testing.T) {
		path := testPath(t)
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		s := Open(path, nil, false, nil)
		if s.Fault() == nil || s.Level("alpha", Land) != RecordOnly {
			t.Fatalf("fault = %v, level = %q", s.Fault(), s.Level("alpha", Land))
		}
	})
}

// Source: docs/datawatch-definitions.md, "Trust levels": sealed with the daemon key when encryption is on
func TestTrustLevelNoPlainTextOnDiskWithAKey(t *testing.T) {
	path := testPath(t)
	commits := 0
	s := Open(path, testKey, false, func() error {
		if _, err := os.Stat(path); commits == 0 && !errors.Is(err, os.ErrNotExist) {
			t.Error("the file was written before the key was saved")
		}
		commits++
		return nil
	})
	if commits != 0 {
		t.Fatalf("opening with no file saved the key %d times", commits)
	}
	mustSet(t, s, "zzq-private-project", Land, Act, "zzq-actor", "zzq-reason")
	if commits != 1 {
		t.Fatalf("commits = %d, want 1", commits)
	}
	data := readFile(t, path)
	if !secfile.IsEncrypted(data) {
		t.Fatal("the file is not sealed")
	}
	for _, word := range []string{"zzq", "land", "projects"} {
		if strings.Contains(string(data), word) {
			t.Errorf("%q is readable on disk", word)
		}
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, err = %v", info.Mode().Perm(), err)
	}
	again := Open(path, testKey, false, nil)
	if got := again.Level("zzq-private-project", Land); got != Act {
		t.Fatalf("after a reload = %q, fault %v", got, again.Fault())
	}
}

// Source: docs/datawatch-definitions.md, "Trust levels": a plain file is sealed at the start that turns encryption on
func TestTrustLevelPlainFileIsSealedOnAdoption(t *testing.T) {
	path := testPath(t)
	writeFile(t, path, []byte(plainLand))
	commits := 0
	s := Open(path, testKey, true, func() error {
		if secfile.IsEncrypted(readFile(t, path)) {
			t.Error("the file was sealed before the key was saved")
		}
		commits++
		return nil
	})
	if err := s.Fault(); err != nil {
		t.Fatal(err)
	}
	if commits != 1 {
		t.Fatalf("commits = %d, want 1", commits)
	}
	if !secfile.IsEncrypted(readFile(t, path)) {
		t.Fatal("the plain file was not sealed")
	}
	if got := Open(path, testKey, false, nil).Level("alpha", Land); got != Act {
		t.Fatalf("after adoption = %q, want act", got)
	}
	sealed := readFile(t, path)
	Open(path, testKey, true, func() error { t.Error("an already sealed file was adopted again"); return nil })
	if !bytes.Equal(readFile(t, path), sealed) {
		t.Error("an already sealed file was rewritten")
	}
}

// Source: docs/datawatch-definitions.md, "Trust levels": a file that cannot be read is left as it is and no change is saved
func TestTrustLevelAdoptionThatCannotBeSealedReadsRecordOnly(t *testing.T) {
	path := testPath(t)
	writeFile(t, path, []byte(plainLand))
	boom := errors.New("boom")
	s := Open(path, testKey, true, func() error { return boom })
	if !errors.Is(s.Fault(), boom) {
		t.Fatalf("fault = %v, want boom", s.Fault())
	}
	if got := s.Level("alpha", Land); got != RecordOnly {
		t.Errorf("level = %q, want record_only", got)
	}
	if string(readFile(t, path)) != plainLand {
		t.Error("the file was changed")
	}
}

// Source: docs/datawatch-definitions.md, "Trust levels": no change is saved
func TestTrustLevelFailedSaveChangesNothing(t *testing.T) {
	boom := errors.New("boom")
	t.Run("key cannot be saved", func(t *testing.T) {
		path := testPath(t)
		var fail error = boom
		s := Open(path, testKey, false, func() error { return fail })
		if err := s.Set("alpha", Land, Act, "ana", "r"); !errors.Is(err, boom) {
			t.Fatalf("err = %v, want boom", err)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Error("a file was written without its key")
		}
		fail = nil
		mustSet(t, s, "alpha", Land, AskFirst, "ana", "saved")
		saved := readFile(t, path)
		fail = boom
		if err := s.Set("alpha", Land, Act, "ana", "not saved"); !errors.Is(err, boom) {
			t.Fatalf("err = %v, want boom", err)
		}
		if s.Level("alpha", Land) != AskFirst || len(s.History("alpha", Land)) != 1 {
			t.Error("a change that was not saved is read back")
		}
		if !bytes.Equal(readFile(t, path), saved) {
			t.Error("a change that was not saved touched the file")
		}
	})
	t.Run("folder cannot be made", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "delivery")
		s := Open(filepath.Join(blocker, "trust.rec"), nil, false, nil)
		writeFile(t, blocker, nil)
		if err := s.Set("alpha", Land, Act, "ana", "r"); err == nil {
			t.Fatal("no error")
		}
		if s.Level("alpha", Land) != RecordOnly {
			t.Error("a change that was not saved is read back")
		}
	})
	t.Run("file cannot be replaced", func(t *testing.T) {
		path := testPath(t)
		s := Open(path, nil, false, nil)
		if err := os.MkdirAll(filepath.Join(path, "in-the-way"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := s.Set("alpha", Land, Act, "ana", "r"); err == nil {
			t.Fatal("no error")
		}
		if s.Level("alpha", Land) != RecordOnly {
			t.Error("a change that was not saved is read back")
		}
	})
}
