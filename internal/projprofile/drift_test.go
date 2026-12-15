package projprofile_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/planrecords"
	"github.com/dmz006/datawatch/internal/projprofile"
)

func driftProject(t *testing.T) (string, *planrecords.Store, *projprofile.Store) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"Makefile": "test:\n", "ci/build.yml": "run: make\n", "VERSION": "1.0.0\n"} {
		writeProjectFile(t, dir, name, text)
	}
	_, records := openStore(t, nil)
	profiles := projprofile.NewStore(records)
	approveFromFiles(t, profiles, dir)
	return dir, records, profiles
}

func writeProjectFile(t *testing.T, dir, name, text string) {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func approveFromFiles(t *testing.T, profiles *projprofile.Store, dir string) {
	t.Helper()
	read := func(file string) projprofile.Evidence {
		raw, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		return projprofile.Evidence{File: file, FileHash: hex.EncodeToString(sum[:])}
	}
	found := func(files ...string) projprofile.Provenance {
		pv := projprofile.Provenance{Mark: projprofile.MarkFound}
		for _, f := range files {
			pv.Evidence = append(pv.Evidence, read(f))
		}
		return pv
	}
	p := fullProfile()
	p.Provenance = map[string]projprofile.Provenance{
		"checks":         found("Makefile", "ci/build.yml"),
		"release_recipe": found("VERSION"),
	}
	rec, err := profiles.Propose("widget", p, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := profiles.Approve("widget", rec.Version, "operator"); err != nil {
		t.Fatal(err)
	}
}

func findings(records *planrecords.Store) []planrecords.Record {
	out, _ := records.List(planrecords.Filter{Kind: planrecords.KindFinding, Project: "widget"})
	return out
}

func check(t *testing.T, profiles *projprofile.Store, dir string) projprofile.Record {
	t.Helper()
	rec, err := profiles.CheckDrift("widget", dir, "tester")
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// Source: operator answer on where the profile lives: a changed file is found by its hash and raised as a finding.
func TestChangedEvidenceFileRaisesOneFinding(t *testing.T) {
	dir, records, profiles := driftProject(t)
	writeProjectFile(t, dir, "Makefile", "test:\n\ttrue # text-zq\n")
	if err := os.Remove(filepath.Join(dir, "ci", "build.yml")); err != nil {
		t.Fatal(err)
	}
	check(t, profiles, dir)
	writeProjectFile(t, dir, "VERSION", "2.0.0\n")
	check(t, profiles, dir)

	got := findings(records)
	if len(got) != 1 {
		t.Fatalf("want one finding while the profile stays changed, got %d", len(got))
	}
	for _, want := range []string{"checks: Makefile", "checks: ci/build.yml"} {
		if !strings.Contains(got[0].Body, want) {
			t.Errorf("finding does not name %q: %q", want, got[0].Body)
		}
	}
	if strings.Contains(got[0].Body, "VERSION") || strings.Contains(got[0].Body, "text-zq") {
		t.Errorf("finding names a file that was unchanged when raised, or quotes a file: %q", got[0].Body)
	}

	writeProjectFile(t, dir, "ci/build.yml", "run: make\n")
	approveFromFiles(t, profiles, dir)
	writeProjectFile(t, dir, "VERSION", "3.0.0\n")
	check(t, profiles, dir)
	if got := findings(records); len(got) != 2 {
		t.Errorf("a change after a new approval is a new finding, got %d", len(got))
	}
}

// Source: operator answer on where the profile lives: a later change in the repository never applies.
func TestChangedFileNeverChangesTheProfile(t *testing.T) {
	dir, _, profiles := driftProject(t)
	before, err := profiles.Get("widget")
	if err != nil {
		t.Fatal(err)
	}
	writeProjectFile(t, dir, "Makefile", "test:\n\tfalse\n")

	after := check(t, profiles, dir)
	if after.State != projprofile.StateChanged {
		t.Errorf("state = %q, want changed", after.State)
	}
	if after.Version != before.Version || after.Content.Hash() != before.Content.Hash() ||
		after.Approved == nil || after.Approved.Hash != before.Approved.Hash ||
		after.Approved.Content.Hash() != before.Approved.Content.Hash() {
		t.Errorf("the approved values moved: before %+v after %+v", before, after)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "Makefile")); err != nil || string(raw) != "test:\n\tfalse\n" {
		t.Errorf("the project file was written: %q %v", raw, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 3 {
		t.Errorf("the project folder gained or lost an entry: %v %v", entries, err)
	}
}

// Source: operator answer on where the profile lives: only a changed file is raised.
func TestUnchangedFilesRaiseNothing(t *testing.T) {
	dir, records, profiles := driftProject(t)
	writeProjectFile(t, dir, "README.md", "not read for the profile\n")
	if rec := check(t, profiles, dir); rec.State != projprofile.StateApproved {
		t.Errorf("state = %q, want approved", rec.State)
	}
	// A project folder that is not there says nothing about its files.
	if rec, err := profiles.CheckDrift("widget", filepath.Join(dir, "gone"), "tester"); err == nil || rec.State != projprofile.StateApproved {
		t.Errorf("missing folder: state %q error %v", rec.State, err)
	}
	if rec, err := profiles.CheckDrift("other", dir, "tester"); err != nil || rec.State != projprofile.StateNone {
		t.Errorf("project with no profile: state %q error %v", rec.State, err)
	}
	if got := findings(records); len(got) != 0 {
		t.Errorf("want no finding, got %+v", got)
	}
}

// Source: supervisor ruling 2026-12-11 on the drift check: while a newer proposal waits, the profile is not checked.
func TestDriftWaitsWhileANewerProposalIsPending(t *testing.T) {
	dir, records, profiles := driftProject(t)
	p := fullProfile()
	p.DefaultBranch = "trunk-zq2"
	if _, err := profiles.Propose("widget", p, "tester"); err != nil {
		t.Fatal(err)
	}
	writeProjectFile(t, dir, "Makefile", "test:\n\tfalse\n")
	if rec := check(t, profiles, dir); rec.State != projprofile.StateProposed {
		t.Errorf("state = %q, want proposed", rec.State)
	}
	if got := findings(records); len(got) != 0 {
		t.Errorf("want no finding while the proposal waits, got %+v", got)
	}
}

// Source: supervisor ruling 2026-12-11 on the drift check: a finding already raised for the same change is not an error.
func TestDriftAcceptsAFindingWithTheSameTitleAlreadyRaised(t *testing.T) {
	dir, records, profiles := driftProject(t)
	cur, err := profiles.Get("widget")
	if err != nil {
		t.Fatal(err)
	}
	title := fmt.Sprintf("Project files changed since profile version %d was approved at %s", cur.Approved.Version, cur.Approved.At)
	if _, err := records.Create(planrecords.Record{Kind: planrecords.KindFinding, Project: "widget", Actor: "tester", Title: title, Body: "raised earlier"}); err != nil {
		t.Fatal(err)
	}
	writeProjectFile(t, dir, "Makefile", "test:\n\tfalse\n")
	if rec := check(t, profiles, dir); rec.State != projprofile.StateChanged {
		t.Errorf("state = %q, want changed", rec.State)
	}
}

// Source: supervisor ruling 2026-12-11 on the drift check: an evidence file is read only inside the project, and a folder is not a file.
func TestEvidenceFileIsARegularFileInsideTheProject(t *testing.T) {
	dir, _, profiles := driftProject(t)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if _, err := projprofile.FileHash(root, "ci"); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("a folder hashed as a file: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "VERSION")
	if err := os.WriteFile(outside, []byte("1.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "VERSION")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "VERSION")); err != nil {
		t.Fatal(err)
	}
	if rec := check(t, profiles, dir); rec.State != projprofile.StateChanged {
		t.Errorf("state = %q, want changed", rec.State)
	}
}
