package algorithm

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/secfile"
)

func openTracker(t *testing.T, path string, key []byte) *Tracker {
	t.Helper()
	tr, err := NewPersistentTracker(path, key)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

// Algorithm Mode state (phase, recorded outputs, abort, reset) is the same
// after a daemon restart.
func TestAlgorithmStateSurvivesRestart(t *testing.T) {
	for name, key := range map[string][]byte{
		"plain":  nil,
		"sealed": []byte("0123456789abcdef0123456789abcdef"),
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "algorithm_state.json")
			same := func(step string, a *Tracker, id string) *Tracker {
				t.Helper()
				b := openTracker(t, path, key)
				if want, got := a.Get(id), b.Get(id); !reflect.DeepEqual(want, got) {
					t.Fatalf("after restart following %s: got %+v, want %+v", step, got, want)
				}
				return b
			}

			tr := openTracker(t, path, key)
			tr.Start("s1")
			tr = same("start", tr, "s1")
			if _, err := tr.Advance("s1", "observed-output"); err != nil {
				t.Fatal(err)
			}
			tr = same("advance", tr, "s1")
			if _, err := tr.Edit("s1", "edited-output"); err != nil {
				t.Fatalf("edit after restart: %v", err)
			}
			tr = same("edit", tr, "s1")

			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if key != nil && (!secfile.IsEncrypted(raw) || strings.Contains(string(raw), "edited-output")) {
				t.Fatalf("state file is not sealed: %q", raw)
			}

			if _, err := tr.Abort("s1"); err != nil {
				t.Fatal(err)
			}
			tr = same("abort", tr, "s1")
			if _, err := tr.Advance("s1", "x"); err == nil {
				t.Fatal("an aborted run advanced after restart")
			}
			tr.Start("s2")
			tr.Reset("s1")
			tr = same("reset", tr, "s1")
			if tr.Get("s1") != nil || tr.Get("s2") == nil {
				t.Fatalf("after reset and restart: %+v", tr.All())
			}
		})
	}
}

// A state file that cannot be read is reported and is never overwritten.
func TestAlgorithmUnreadableStateIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "algorithm_state.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	tr, err := NewPersistentTracker(path, nil)
	if err == nil {
		t.Fatal("want an error for an unreadable state file")
	}
	if tr == nil {
		t.Fatal("want a usable tracker")
	}
	tr.Start("s1")
	if raw, _ := os.ReadFile(path); string(raw) != "not json" {
		t.Fatalf("unreadable file was overwritten: %q", raw)
	}
}
