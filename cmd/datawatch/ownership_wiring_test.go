package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	auditpkg "github.com/dmz006/datawatch/internal/audit"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/ownership"
)

// Source: docs/operations.md "Ownership ledger", every write is in the audit log as ownership_row_created or ownership_row_updated.
func TestOwnershipWiringAuditsWritesInBothFormats(t *testing.T) {
	dir := t.TempDir()
	auditLog, err := auditpkg.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = auditLog.Close() }()
	if err := auditLog.EnableCEFMirror(); err != nil {
		t.Fatal(err)
	}
	prev := ownership.Default()
	ownership.SetDefault(nil)
	defer ownership.SetDefault(prev)

	wireOwnershipLedger(&config.Config{DataDir: dir, Hostname: "host-a"}, make([]byte, 32), auditLog)

	name := "/work/a=1\nb\rc"
	row, err := ownership.Default().Register(ownership.Row{
		Kind: ownership.KindWorktree, Name: name, Repository: "/src/repo",
		Owner:     ownership.Ref{Level: ownership.LevelTask, ID: "t1"},
		EndsWhen:  ownership.EndsWhen{Rule: ownership.EndsWithOwner},
		CreatedBy: ownership.Creator{Place: "test", Actor: "operator"},
	})
	if err != nil || row.ID == "" {
		t.Fatalf("register: id %q, err %v", row.ID, err)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "ownership", row.UID+".json")); err != nil || strings.Contains(string(raw), "/work/a") {
		t.Fatalf("row file not sealed with the key: %v", err)
	}
	if _, err := ownership.Default().End(row.ID); err != nil {
		t.Fatal(err)
	}

	entries, err := auditLog.Read(auditpkg.QueryFilter{})
	if err != nil || len(entries) != 2 {
		t.Fatalf("entries = %d, err %v", len(entries), err)
	}
	seen := map[string]bool{}
	actors := map[string]string{auditpkg.ActionOwnershipRowCreated: "operator", auditpkg.ActionOwnershipRowUpdated: "system"}
	for _, e := range entries {
		seen[e.Action] = true
		if e.Actor != actors[e.Action] {
			t.Errorf("%s actor = %q", e.Action, e.Actor)
		}
		if e.Subject != name || e.Details["machine"] != "host-a" || e.Details["owner_id"] != "t1" {
			t.Errorf("JSON-lines entry lost fields: %+v", e)
		}
	}
	if !seen[auditpkg.ActionOwnershipRowCreated] || !seen[auditpkg.ActionOwnershipRowUpdated] {
		t.Errorf("actions = %v", seen)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "audit.log.cef"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("CEF lines = %d: %q", len(lines), raw)
	}
	for i, want := range []string{"|105|OwnershipRowCreated|3|", "|106|OwnershipRowUpdated|3|"} {
		if !strings.Contains(lines[i], want) {
			t.Errorf("line %d lacks %q: %q", i, want, lines[i])
		}
		if !strings.Contains(lines[i], `deviceCustomString6=/work/a\=1\nb\rc`) || strings.Contains(lines[i], "\r") {
			t.Errorf("line %d subject not escaped: %q", i, lines[i])
		}
	}
}

// Source: card B5-22, the daemon opens the ownership ledger at start.
func TestDaemonStart_OpensTheOwnershipLedger(t *testing.T) {
	d := startStartupDaemon(t, "")
	d.release()
	d.waitFor("the ownership ledger folder", func() bool {
		_, err := os.Stat(filepath.Join(d.data, "ownership"))
		return err == nil
	})
}
