package reqsource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func markFileFakeHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func markFileFakeDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "data")
}

func TestSrcMarkFileKeepsTheStartLineAcrossRestart(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 9, 12, 30, 0, 0, time.UTC)

	t.Run("a fresh folder is not enabled and has no mark", func(t *testing.T) {
		dir := markFileFakeDir(t)
		store := NewSourceMarkFile(dir)
		enabled, err := store.EnabledBefore()
		if err != nil || enabled {
			t.Fatalf("EnabledBefore = (%v, %v), want (false, nil)", enabled, err)
		}
		_, found, err := store.Load()
		if err != nil || found {
			t.Fatalf("Load = (found=%v, err=%v), want (false, nil)", found, err)
		}
		if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("folder state after fresh reads = %v, want nonexistent", err)
		}
	})

	t.Run("Save, restart, Load gives the same start line", func(t *testing.T) {
		dir := markFileFakeDir(t)
		want := SourceMark{Sources: map[string]SourceCapture{
			"inbox": {At: now, Keys: map[string]bool{"a": true, "b": true}},
			"board": {At: now, Keys: map[string]bool{"c": true}},
		}}
		store := NewSourceMarkFile(dir)
		if err := store.Save(want); err != nil {
			t.Fatalf("Save: %v", err)
		}
		again := NewSourceMarkFile(dir)
		enabled, err := again.EnabledBefore()
		if err != nil || !enabled {
			t.Fatalf("EnabledBefore after restart = (%v, %v), want (true, nil)", enabled, err)
		}
		got, found, err := again.Load()
		if err != nil || !found {
			t.Fatalf("Load after restart = (found=%v, err=%v), want (true, nil)", found, err)
		}
		if len(got.Sources) != len(want.Sources) {
			t.Fatalf("source count = %d, want %d", len(got.Sources), len(want.Sources))
		}
		for name, wantCap := range want.Sources {
			gotCap, ok := got.Sources[name]
			if !ok {
				t.Fatalf("source %q missing after restart", name)
			}
			if len(gotCap.Keys) != len(wantCap.Keys) {
				t.Fatalf("source %q keys = %v, want %v", name, gotCap.Keys, wantCap.Keys)
			}
			for k, v := range wantCap.Keys {
				if gotCap.Keys[k] != v {
					t.Fatalf("source %q keys = %v, want %v", name, gotCap.Keys, wantCap.Keys)
				}
			}
			if !gotCap.At.Equal(wantCap.At) {
				t.Fatalf("source %q At = %v, want %v", name, gotCap.At, wantCap.At)
			}
		}
	})

	t.Run("two Saves, Load returns the second", func(t *testing.T) {
		dir := markFileFakeDir(t)
		store := NewSourceMarkFile(dir)
		first := SourceMark{Sources: map[string]SourceCapture{
			"one": {At: now, Keys: map[string]bool{"x": true}},
		}}
		second := SourceMark{Sources: map[string]SourceCapture{
			"two": {At: now, Keys: map[string]bool{"y": true}},
		}}
		if err := store.Save(first); err != nil {
			t.Fatalf("Save first: %v", err)
		}
		if err := store.Save(second); err != nil {
			t.Fatalf("Save second: %v", err)
		}
		got, found, err := NewSourceMarkFile(dir).Load()
		if err != nil || !found {
			t.Fatalf("Load = (found=%v, err=%v), want the second mark", found, err)
		}
		if _, ok := got.Sources["two"]; !ok {
			t.Fatalf("sources = %v, want the second save (two)", got.Sources)
		}
		if _, ok := got.Sources["one"]; ok {
			t.Fatalf("sources = %v, second save must replace the first", got.Sources)
		}
	})

	t.Run("both files are 0600 after Save", func(t *testing.T) {
		dir := markFileFakeDir(t)
		mark := SourceMark{Sources: map[string]SourceCapture{
			"inbox": {At: now, Keys: map[string]bool{"a": true}},
		}}
		if err := NewSourceMarkFile(dir).Save(mark); err != nil {
			t.Fatalf("Save: %v", err)
		}
		for _, name := range []string{"sources_start_mark.json", "sources_enabled"} {
			fi, err := os.Stat(filepath.Join(dir, name))
			if err != nil {
				t.Fatalf("stat %s: %v", name, err)
			}
			if fi.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode = %v, want 0600", name, fi.Mode().Perm())
			}
		}
	})

	t.Run("the real Reconcile uses the saved start line", func(t *testing.T) {
		dir := markFileFakeDir(t)
		seen := &recFakeSeen{keys: map[string]bool{}}
		alarm := &recFakeAlarm{}
		src := &recFakeSource{name: "src", occs: []string{"MARKERKEY-1"}}
		res, err := Reconcile(ctx, NewSourceMarkFile(dir), seen, alarm,
			markFileFakeHash, []OccurrenceSource{src.occurrenceSource()}, now)
		if err != nil {
			t.Fatalf("pass 1: %v", err)
		}
		if res.Captured != 1 || res.Created != 0 {
			t.Fatalf("pass 1 = %+v, want captured=1 created=0", res)
		}
		if src.created != 0 {
			t.Fatalf("Create calls in pass 1 = %d, want 0", src.created)
		}

		src.occs = []string{"MARKERKEY-1", "MARKERKEY-2"}
		res2, err := Reconcile(ctx, NewSourceMarkFile(dir), seen, alarm,
			markFileFakeHash, []OccurrenceSource{src.occurrenceSource()}, now)
		if err != nil {
			t.Fatalf("pass 2: %v", err)
		}
		if res2.Created != 1 || src.created != 1 || src.createdKey != "MARKERKEY-2" {
			t.Fatalf("pass 2 created=%d calls=%d key=%q, want exactly MARKERKEY-2 once",
				res2.Created, src.created, src.createdKey)
		}

		data, err := os.ReadFile(filepath.Join(dir, "sources_start_mark.json"))
		if err != nil {
			t.Fatalf("read mark: %v", err)
		}
		if strings.Contains(string(data), "MARKERKEY") {
			t.Fatalf("mark file holds raw occurrence keys: %s", data)
		}
	})

	t.Run("a removed mark file is a lost mark, never a fresh start", func(t *testing.T) {
		dir := markFileFakeDir(t)
		mark := SourceMark{Sources: map[string]SourceCapture{
			"src": {At: now, Keys: map[string]bool{markFileFakeHash("one"): true}},
		}}
		if err := NewSourceMarkFile(dir).Save(mark); err != nil {
			t.Fatalf("Save: %v", err)
		}
		if err := os.Remove(filepath.Join(dir, "sources_start_mark.json")); err != nil {
			t.Fatalf("remove mark: %v", err)
		}
		again := NewSourceMarkFile(dir)
		enabled, err := again.EnabledBefore()
		if err != nil || !enabled {
			t.Fatalf("EnabledBefore = (%v, %v), want (true, nil)", enabled, err)
		}
		_, found, err := again.Load()
		if err != nil || found {
			t.Fatalf("Load = (found=%v, err=%v), want (false, nil)", found, err)
		}
		src := &recFakeSource{name: "src", occs: []string{"one"}}
		_, err = Reconcile(ctx, again, &recFakeSeen{keys: map[string]bool{}}, &recFakeAlarm{},
			markFileFakeHash, []OccurrenceSource{src.occurrenceSource()}, now)
		if !errors.Is(err, ErrNoSourceMark) {
			t.Fatalf("Reconcile error = %v, want ErrNoSourceMark", err)
		}
		if src.created != 0 {
			t.Fatalf("Create calls = %d, want 0", src.created)
		}
	})

	t.Run("a broken mark file is a lost mark and never rewritten", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "data")
		markPath := filepath.Join(dir, "sources_start_mark.json")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		src := &recFakeSource{name: "src", occs: []string{"one"}}

		for _, broken := range []string{"{", "{}"} {
			if err := os.WriteFile(markPath, []byte(broken), 0o600); err != nil {
				t.Fatalf("write broken mark: %v", err)
			}
			again := NewSourceMarkFile(dir)
			_, found, err := again.Load()
			if err == nil || found {
				t.Fatalf("Load(%q) = (found=%v, err=%v), want an error", broken, found, err)
			}
			_, err = Reconcile(ctx, again, &recFakeSeen{keys: map[string]bool{}}, &recFakeAlarm{},
				markFileFakeHash, []OccurrenceSource{src.occurrenceSource()}, now)
			if !errors.Is(err, ErrNoSourceMark) {
				t.Fatalf("Reconcile(%q) error = %v, want ErrNoSourceMark", broken, err)
			}
			if src.created != 0 {
				t.Fatalf("Create calls after %q = %d, want 0", broken, src.created)
			}
			data, err := os.ReadFile(markPath)
			if err != nil {
				t.Fatalf("read mark back: %v", err)
			}
			if string(data) != broken {
				t.Fatalf("mark bytes after the failed pass = %q, want unchanged %q", data, broken)
			}
		}
	})

	t.Run("the mark path is a directory", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "data")
		markPath := filepath.Join(dir, "sources_start_mark.json")
		if err := os.MkdirAll(markPath, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		_, _, err := NewSourceMarkFile(dir).Load()
		if err == nil {
			t.Fatal("Load = nil error, want an error for a directory mark path")
		}
	})

	t.Run("the dir is a regular file", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(dir, []byte("x"), 0o600); err != nil {
			t.Fatalf("replace with a file: %v", err)
		}
		store := NewSourceMarkFile(dir)
		if _, err := store.EnabledBefore(); err == nil {
			t.Fatal("EnabledBefore = nil error, want an error")
		}
		if _, _, err := store.Load(); err == nil {
			t.Fatal("Load = nil error, want an error")
		}
		err := store.Save(SourceMark{Sources: map[string]SourceCapture{
			"src": {At: now, Keys: map[string]bool{markFileFakeHash("one"): true}},
		}})
		if err == nil {
			t.Fatal("Save = nil error, want an error")
		}
	})

	t.Run("a blocked mark temp name stops the Save", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "data")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "sources_start_mark.json.tmp"), 0o700); err != nil {
			t.Fatalf("mkdir tmp: %v", err)
		}
		mark := SourceMark{Sources: map[string]SourceCapture{
			"src": {At: now, Keys: map[string]bool{markFileFakeHash("one"): true}},
		}}
		again := NewSourceMarkFile(dir)
		enabled, err := again.EnabledBefore()
		if err != nil || enabled {
			t.Fatalf("EnabledBefore = (%v, %v), want (false, nil)", enabled, err)
		}
		if _, found, err := again.Load(); err != nil || found {
			t.Fatalf("Load = (found=%v, err=%v), want (false, nil)", found, err)
		}
		if err := again.Save(mark); err == nil {
			t.Fatal("Save = nil error, want an error for a blocked tmp name")
		}
	})

	t.Run("a blocked enabled temp name leaves the saved mark usable", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "data")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		blocker := filepath.Join(dir, "sources_enabled.tmp")
		if err := os.MkdirAll(blocker, 0o700); err != nil {
			t.Fatalf("mkdir tmp: %v", err)
		}
		mark := SourceMark{Sources: map[string]SourceCapture{
			"src": {At: now, Keys: map[string]bool{markFileFakeHash("captured"): true}},
		}}
		if err := NewSourceMarkFile(dir).Save(mark); err == nil {
			t.Fatal("Save = nil error, want an error for a blocked tmp name")
		}
		again := NewSourceMarkFile(dir)
		enabled, err := again.EnabledBefore()
		if err != nil || enabled {
			t.Fatalf("EnabledBefore = (%v, %v), want (false, nil)", enabled, err)
		}
		got, found, err := again.Load()
		if err != nil || !found {
			t.Fatalf("Load = (found=%v, err=%v), want the saved mark", found, err)
		}
		captured := got.Sources["src"]
		if !captured.At.Equal(now) || !captured.Keys[markFileFakeHash("captured")] {
			t.Fatalf("saved mark = %+v, want the one just Saved", captured)
		}

		if err := os.RemoveAll(blocker); err != nil {
			t.Fatalf("remove blocker: %v", err)
		}
		src := &recFakeSource{name: "src", occs: []string{"captured", "captured-2"}}
		res, err := Reconcile(ctx, NewSourceMarkFile(dir),
			&recFakeSeen{keys: map[string]bool{}}, &recFakeAlarm{},
			markFileFakeHash, []OccurrenceSource{src.occurrenceSource()}, now)
		if err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		if res.Created != 1 || src.created != 1 || src.createdKey != "captured-2" {
			t.Fatalf("Reconcile created=%d calls=%d key=%q, want exactly captured-2 once",
				res.Created, src.created, src.createdKey)
		}
	})
}
