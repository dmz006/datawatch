package platformcontext

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/secfile"
)

// Source: docs/rtk-integration.md, old blocks are cleaned once per file and the record says which files are done.
func TestCleanupRecordRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "record.json")
	r, err := LoadCleanupRecord(path, nil)
	if err != nil || r.Finished("/p/AGENT.md") {
		t.Fatalf("a missing record must load empty: %v", err)
	}
	before := time.Now().Add(-time.Second)
	if err := r.Finish("/p/AGENT.md", CleanupRemoved); err != nil {
		t.Fatal(err)
	}
	again, err := LoadCleanupRecord(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !again.Finished("/p/AGENT.md") || again.Finished("/p/CLAUDE.md") {
		t.Error("the reloaded record does not hold exactly the finished path")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]struct {
		Outcome string    `json:"outcome"`
		At      time.Time `json:"at"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatalf("record is not JSON: %v", err)
	}
	if got := saved["/p/AGENT.md"]; got.Outcome != CleanupRemoved || got.At.Before(before) {
		t.Errorf("saved entry = %+v", got)
	}
}

// Source: docs/rtk-integration.md, the record is replaced atomically, so a failed write keeps the old one.
func TestCleanupRecordFailedWriteKeepsTheOldRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "record.json")
	r, err := LoadCleanupRecord(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Finish("/p/AGENT.md", CleanupNothing); err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := r.Finish("/p/CLAUDE.md", CleanupUnsafe); err == nil {
		t.Fatal("a failed write returned no error")
	}
	if r.Finished("/p/CLAUDE.md") {
		t.Error("a path that was not saved reads as finished")
	}
	if now, err := os.ReadFile(path); err != nil || string(now) != string(old) {
		t.Errorf("the old record changed: %s (%v)", now, err)
	}
}

// Source: docs/rtk-integration.md, a record that cannot be read changes nothing.
func TestCleanupRecordUnreadableIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "record.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, err := LoadCleanupRecord(path, nil); err == nil || r != nil {
		t.Fatalf("a damaged record loaded: %v %v", r, err)
	}
}

// Source: docs/rtk-integration.md, the record is encrypted like the data files beside it.
func TestCleanupRecordSealedWithAKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "record.json")
	key := make([]byte, 32)
	r, err := LoadCleanupRecord(path, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Finish("/p/AGENT.md", CleanupRemoved); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !secfile.IsEncrypted(raw) {
		t.Fatalf("record stored in the clear (%v)", err)
	}
	again, err := LoadCleanupRecord(path, key)
	if err != nil || !again.Finished("/p/AGENT.md") {
		t.Fatalf("sealed record did not reload: %v", err)
	}
}
