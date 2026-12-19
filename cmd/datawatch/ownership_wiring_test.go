package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	auditpkg "github.com/dmz006/datawatch/internal/audit"
	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/llm/scratch"
	"github.com/dmz006/datawatch/internal/ownership"
	planrecordspkg "github.com/dmz006/datawatch/internal/planrecords"
)

// Source: docs/operations.md "Ownership ledger": when a session ends, temporary files and folders known only from the ledger are removed with cleanup_mode on.
func TestLedgerOnlyPathIsRemovedOnlyWhenCleanupIsOn(t *testing.T) {
	prev := ownership.Default()
	ownership.SetDefault(nil)
	defer ownership.SetDefault(prev)
	scratch.SetCleanupMode(nil)
	t.Cleanup(func() { scratch.SetCleanupMode(nil) })

	cfg := &config.Config{DataDir: t.TempDir(), Hostname: "host-a"}
	cfg.Autonomous.Automation.CleanupMode = "on"
	wireOwnershipLedger(cfg, make([]byte, 32), nil)

	// A row an earlier daemon run left: the path is in the ledger but not in this process's record.
	path := filepath.Join(t.TempDir(), "datawatch-old-task.txt")
	if err := os.WriteFile(path, []byte("task"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ownership.Default().Register(ownership.Row{
		Kind: ownership.KindFolder, Name: path,
		Owner:     ownership.Ref{Level: ownership.LevelSession, ID: "old-sid"},
		EndsWhen:  ownership.EndsWhen{Rule: ownership.EndsWithOwner},
		CreatedBy: ownership.Creator{Place: "scratch.RecordPath"},
	}); err != nil {
		t.Fatal(err)
	}

	scratch.ReleaseSession("old-sid")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("ledger-only path with cleanup_mode on still exists: %v", err)
	}
}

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

var findingAudit []string

func openFindingStore(t *testing.T, projects map[string]config.ProjectConfigEntry) (ownershipFindingStore, *planrecordspkg.Store) {
	t.Helper()
	findingAudit = nil
	records, err := planrecordspkg.Open(t.TempDir(), nil, planrecordspkg.Options{
		Audit: func(action, subject string, details map[string]any) { findingAudit = append(findingAudit, action) },
	})
	if err != nil {
		t.Fatalf("open plan records: %v", err)
	}
	return ownershipFindingStore{records: records, projects: projects}, records
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestOwnershipFindingsAreRaisedOnceClosedAndRaisedAgain(t *testing.T) {
	s, records := openFindingStore(t, map[string]config.ProjectConfigEntry{
		"alpha": {Dir: "/work/alpha"}, "beta": {Dir: "/work/beta"},
	})
	f := autonomous.OwnershipFinding{Repository: "/work/beta", Title: "no owner: branch automaton/x", Body: "none"}
	for i := 0; i < 2; i++ {
		if err := s.Raise(f); err != nil {
			t.Fatalf("raise %d: %v", i, err)
		}
	}
	all, _ := records.List(planrecordspkg.Filter{Kind: planrecordspkg.KindFinding})
	if len(all) != 1 || all[0].Project != "beta" || len(findingAudit) != 1 {
		t.Fatalf("records after two raises: %+v, events %q", all, findingAudit)
	}
	triaged := planrecordspkg.StateTriaged
	if _, err := records.Update(all[0].ID, planrecordspkg.Patch{State: &triaged}); err != nil {
		t.Fatal(err)
	}
	if err := s.Raise(f); err != nil {
		t.Fatal(err)
	}
	if got, _ := records.Get(all[0].ID); got.State != triaged {
		t.Fatalf("a finding the operator triaged went back to %s", got.State)
	}
	other := autonomous.OwnershipFinding{Repository: "/work/alpha", Title: "no owner: folder /other"}
	if err := s.Raise(other); err != nil {
		t.Fatal(err)
	}
	open, _ := s.Open()
	if len(open) != 2 {
		t.Fatalf("open = %+v", open)
	}
	if err := s.Close(f); err != nil {
		t.Fatal(err)
	}
	if open, _ := s.Open(); len(open) != 1 || open[0].Title != other.Title {
		t.Fatalf("after closing one finding the open ones are %+v", open)
	}
	if err := s.Raise(f); err != nil {
		t.Fatal(err)
	}
	if open, _ := s.Open(); len(open) != 2 {
		t.Fatalf("not raised again after it came back: %+v", open)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestOwnershipFindingNeedsARegisteredProject(t *testing.T) {
	s, _ := openFindingStore(t, map[string]config.ProjectConfigEntry{"alpha": {Dir: "/work/alpha"}, "beta": {Dir: "/work/beta"}})
	if err := s.Raise(autonomous.OwnershipFinding{Repository: "/elsewhere", Title: "no owner: folder /x"}); err == nil {
		t.Error("a finding was written for a folder no project holds")
	}
	blank, _ := openFindingStore(t, map[string]config.ProjectConfigEntry{"alpha": {Dir: ""}, "beta": {Dir: "/work/beta"}})
	if err := blank.Raise(autonomous.OwnershipFinding{Title: "no owner: folder /x"}); err == nil {
		t.Error("a project with no folder took a finding that names no repository")
	}
	one, _ := openFindingStore(t, map[string]config.ProjectConfigEntry{"alpha": {Dir: "/work/alpha"}})
	if err := one.Raise(autonomous.OwnershipFinding{Title: "no owner: folder /x"}); err != nil {
		t.Errorf("the only project did not take it: %v", err)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestWiredOwnershipFindingsReachThePlanRecords(t *testing.T) {
	records, err := planrecordspkg.Open(t.TempDir(), nil, planrecordspkg.Options{})
	if err != nil {
		t.Fatal(err)
	}
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	orphan := filepath.Join(temp, "datawatch-orphan")
	if err := os.Mkdir(orphan, 0o700); err != nil {
		t.Fatal(err)
	}
	ledger, err := ownership.Open(t.TempDir(), nil, ownership.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ownership.SetDefault(ledger)
	t.Cleanup(func() {
		ownership.SetDefault(nil)
		autonomous.SetOwnershipFindingWriter(nil)
	})
	mgr, err := autonomous.NewManager(t.TempDir(), autonomous.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}

	wireOwnershipFindings(&config.Config{}, nil)
	mgr.ReconcileOwnership()
	if all, _ := records.List(planrecordspkg.Filter{Kind: planrecordspkg.KindFinding}); len(all) != 0 {
		t.Fatalf("a finding was written with no plan records: %+v", all)
	}
	wireOwnershipFindings(&config.Config{Projects: map[string]config.ProjectConfigEntry{"alpha": {Dir: "/work/alpha"}}}, records)
	mgr.ReconcileOwnership()
	all, _ := records.List(planrecordspkg.Filter{Kind: planrecordspkg.KindFinding})
	if len(all) != 1 || all[0].Title != "no owner: folder "+orphan || all[0].Project != "alpha" {
		t.Fatalf("findings = %+v", all)
	}
}

// Source: rules-and-recipes.md rule 12, "Everything datawatch or its sessions create has an owner and an end in the ledger. Something with no owner is a finding."
func TestOwnershipFindingCloseReportsAFindingItCouldNotUpdate(t *testing.T) {
	dir := t.TempDir()
	records, err := planrecordspkg.Open(dir, nil, planrecordspkg.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s := ownershipFindingStore{records: records, projects: map[string]config.ProjectConfigEntry{"alpha": {Dir: "/work/alpha"}}}
	f := autonomous.OwnershipFinding{Repository: "/work/alpha", Title: "no owner: folder /x"}
	if err := s.Raise(f); err != nil {
		t.Fatal(err)
	}
	var folders []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			folders = append(folders, path)
		}
		return nil
	})
	for i := len(folders) - 1; i >= 0; i-- {
		if err := os.Chmod(folders[i], 0o500); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, f := range folders {
			_ = os.Chmod(f, 0o700)
		}
	})
	if err := s.Close(f); err == nil {
		t.Error("a finding that could not be written was reported closed")
	}
}
