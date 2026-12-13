package projprofile_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/planrecords"
	"github.com/dmz006/datawatch/internal/projprofile"
)

func fullProfile() projprofile.Profile {
	return projprofile.Profile{
		Repository:     "https://host.example/team/widget.git",
		DefaultBranch:  "trunk-zq1",
		Pack:           "pack-zq2",
		PackProfile:    "packprofile-zq3",
		Overlay:        "overlay-zq4",
		LandingKind:    projprofile.LandingPullRequest,
		MergeMethod:    projprofile.MergeSquash,
		TargetBranches: []string{"trunk-zq1", "release-zq5"},
		Checks: []projprofile.Check{{Name: "check-zq6", Kind: projprofile.CheckTest,
			Command: "make test-zq7", Source: "Makefile-zq8"}},
		ReleaseRecipe: projprofile.ReleaseTag,
		RealUse:       projprofile.RealUse{Kind: projprofile.RealUseHostInstance, Description: "open page-zq9", Command: "run-zq10"},
		Limits:        []projprofile.Setting{{Key: "limit-zq11", Value: "value-zq12"}},
		Shares:        []projprofile.Setting{{Key: "share-zq13", Value: "value-zq14"}},
		Provenance: map[string]projprofile.Provenance{
			"checks": {Mark: projprofile.MarkFound, Evidence: []projprofile.Evidence{
				{File: "build/Makefile-zq15", Line: 3, FileHash: "hash-zq16", Commit: "commit-zq17"}}},
			"overlay": {Mark: projprofile.MarkNothingFound},
		},
	}
}

func openStore(t *testing.T, sealer planrecords.Sealer, opts ...planrecords.Options) (string, *planrecords.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := planrecords.Open(dir, sealer, opts...)
	if err != nil {
		t.Fatalf("planrecords.Open: %v", err)
	}
	return dir, st
}

// Source: operator answers Q-A8, Q-A9 and Q-A11 and design 4.3 "The project profile" (the field list).
func TestProfileValidatesEveryField(t *testing.T) {
	if err := fullProfile().Validate(); err != nil {
		t.Fatalf("a full profile must be valid: %v", err)
	}
	if err := (projprofile.Profile{}).Validate(); err != nil {
		t.Fatalf("a profile where nothing was found must be valid: %v", err)
	}
	for _, k := range []projprofile.LandingKind{"direct", "pull_request", "fork_pull_request", "none"} {
		p := fullProfile()
		p.LandingKind = k
		if err := p.Validate(); err != nil {
			t.Errorf("landing kind %q must be accepted: %v", k, err)
		}
	}
	for _, repo := range []string{"git@host.example:team/widget.git", "ssh://git@host.example/team/widget.git"} {
		p := fullProfile()
		p.Repository = repo
		if err := p.Validate(); err != nil {
			t.Errorf("%q signs in by key and must be accepted: %v", repo, err)
		}
	}
	for name, c := range map[string]struct {
		field string
		bad   func(*projprofile.Profile)
	}{
		"repository with a password":     {"repository", func(p *projprofile.Profile) { p.Repository = "https://u:fake-pw@host.example/x.git" }},
		"repository with a token":        {"repository", func(p *projprofile.Profile) { p.Repository = "https://fake-pw@host.example/x.git" }},
		"repository that cannot be read": {"repository", func(p *projprofile.Profile) { p.Repository = "https://u:fake-pw/x@host.example/x.git" }},
		"repository on two lines":        {"repository", func(p *projprofile.Profile) { p.Repository = "a\nb" }},
		"branch with a space":            {"default_branch", func(p *projprofile.Profile) { p.DefaultBranch = "a b" }},
		"branch like an option":          {"default_branch", func(p *projprofile.Profile) { p.DefaultBranch = "-x" }},
		"branch like a forced refspec":   {"default_branch", func(p *projprofile.Profile) { p.DefaultBranch = "+main" }},
		"branch like a refspec":          {"default_branch", func(p *projprofile.Profile) { p.DefaultBranch = "main:other" }},
		"pack on two lines":              {"pack", func(p *projprofile.Profile) { p.Pack = "a\nb" }},
		"pack profile padded":            {"pack_profile", func(p *projprofile.Profile) { p.PackProfile = " go" }},
		"overlay on two lines":           {"overlay", func(p *projprofile.Profile) { p.Overlay = "a\nb" }},
		"later landing kind":             {"landing_kind", func(p *projprofile.Profile) { p.LandingKind = "change_review" }},
		"other later landing kind":       {"landing_kind", func(p *projprofile.Profile) { p.LandingKind = "patch_mail" }},
		"merge method":                   {"merge_method", func(p *projprofile.Profile) { p.MergeMethod = "octopus" }},
		"target branch twice":            {"target_branches", func(p *projprofile.Profile) { p.TargetBranches = []string{"a", "a"} }},
		"empty target branch":            {"target_branches", func(p *projprofile.Profile) { p.TargetBranches = []string{""} }},
		"check with no name":             {"checks", func(p *projprofile.Profile) { p.Checks[0].Name = "" }},
		"check kind":                     {"checks", func(p *projprofile.Profile) { p.Checks[0].Kind = "lint" }},
		"check with no command":          {"checks", func(p *projprofile.Profile) { p.Checks[0].Command = " " }},
		"check named twice":              {"checks", func(p *projprofile.Profile) { p.Checks = append(p.Checks, p.Checks[0]) }},
		"release recipe":                 {"release_recipe", func(p *projprofile.Profile) { p.ReleaseRecipe = "ship_it" }},
		"real use kind":                  {"real_use", func(p *projprofile.Profile) { p.RealUse.Kind = "telepathy" }},
		"real use with no kind":          {"real_use", func(p *projprofile.Profile) { p.RealUse.Kind = "" }},
		"limit with no key":              {"limits", func(p *projprofile.Profile) { p.Limits[0].Key = "" }},
		"share set twice":                {"shares", func(p *projprofile.Profile) { p.Shares = append(p.Shares, p.Shares[0]) }},
		"evidence for no field": {"provenance", func(p *projprofile.Profile) {
			p.Provenance["colour"] = projprofile.Provenance{Mark: projprofile.MarkInferred}
		}},
		"unknown mark": {"provenance", func(p *projprofile.Profile) { p.Provenance["pack"] = projprofile.Provenance{Mark: "guessed"} }},
		"found with no evidence": {"provenance", func(p *projprofile.Profile) {
			p.Provenance["pack"] = projprofile.Provenance{Mark: projprofile.MarkFound}
		}},
		"nothing found with evidence": {"provenance", func(p *projprofile.Profile) {
			p.Provenance["pack"] = projprofile.Provenance{Mark: projprofile.MarkNothingFound, Evidence: []projprofile.Evidence{{File: "a", FileHash: "h"}}}
		}},
		"evidence outside the repository": {"provenance", func(p *projprofile.Profile) {
			p.Provenance["pack"] = projprofile.Provenance{Mark: projprofile.MarkFound, Evidence: []projprofile.Evidence{{File: "../x", FileHash: "h"}}}
		}},
		"evidence with no file hash": {"provenance", func(p *projprofile.Profile) {
			p.Provenance["pack"] = projprofile.Provenance{Mark: projprofile.MarkFound, Evidence: []projprofile.Evidence{{File: "a"}}}
		}},
		"password on a non-web address": {"repository", func(p *projprofile.Profile) { p.Repository = "ssh://u:fake-pw@host.example/x.git" }},
		"branch with two dots":          {"default_branch", func(p *projprofile.Profile) { p.DefaultBranch = "a..b" }},
		"target branch like an option":  {"target_branches", func(p *projprofile.Profile) { p.TargetBranches = []string{"-x"} }},
		"check with no kind":            {"checks", func(p *projprofile.Profile) { p.Checks[0].Kind = "" }},
		"provenance with no mark":       {"provenance", func(p *projprofile.Profile) { p.Provenance["pack"] = projprofile.Provenance{} }},
		"evidence at an absolute path": {"provenance", func(p *projprofile.Profile) {
			p.Provenance["pack"] = projprofile.Provenance{Mark: projprofile.MarkFound, Evidence: []projprofile.Evidence{{File: "/x", FileHash: "h"}}}
		}},
		"evidence path that climbs out": {"provenance", func(p *projprofile.Profile) {
			p.Provenance["pack"] = projprofile.Provenance{Mark: projprofile.MarkFound, Evidence: []projprofile.Evidence{{File: "a/../../x", FileHash: "h"}}}
		}},
		"evidence naming the parent folder": {"provenance", func(p *projprofile.Profile) {
			p.Provenance["pack"] = projprofile.Provenance{Mark: projprofile.MarkFound, Evidence: []projprofile.Evidence{{File: "..", FileHash: "h"}}}
		}},
		"branch ending in .lock":          {"default_branch", func(p *projprofile.Profile) { p.DefaultBranch = "x.lock" }},
		"branch that is a lone @":         {"default_branch", func(p *projprofile.Profile) { p.DefaultBranch = "@" }},
		"branch with a reflog suffix":     {"default_branch", func(p *projprofile.Profile) { p.DefaultBranch = "@{1}" }},
		"branch with a double slash":      {"default_branch", func(p *projprofile.Profile) { p.DefaultBranch = "a//b" }},
		"branch starting with a slash":    {"default_branch", func(p *projprofile.Profile) { p.DefaultBranch = "/x" }},
		"branch ending with a slash":      {"default_branch", func(p *projprofile.Profile) { p.DefaultBranch = "x/" }},
		"branch ending with a dot":        {"default_branch", func(p *projprofile.Profile) { p.DefaultBranch = "x." }},
		"branch part starting with a dot": {"default_branch", func(p *projprofile.Profile) { p.DefaultBranch = ".x" }},
		"branch with a control character": {"default_branch", func(p *projprofile.Profile) { p.DefaultBranch = "a\x01b" }},
		"branch with a unicode space":     {"default_branch", func(p *projprofile.Profile) { p.DefaultBranch = "a\u00a0b" }},
		"evidence line below zero": {"provenance", func(p *projprofile.Profile) {
			p.Provenance["pack"] = projprofile.Provenance{Mark: projprofile.MarkFound, Evidence: []projprofile.Evidence{{File: "a", Line: -1, FileHash: "h"}}}
		}},
	} {
		p := fullProfile()
		c.bad(&p)
		err := p.Validate()
		if err == nil || !strings.Contains(err.Error(), c.field) {
			t.Errorf("%s: want a refusal naming %s, got %v", name, c.field, err)
			continue
		}
		if strings.Contains(err.Error(), "fake-pw") {
			t.Errorf("%s: the refusal repeats the password: %v", name, err)
		}
		_, st := openStore(t, nil)
		if _, err := projprofile.NewStore(st).Propose("widget", p, "tester"); err == nil {
			t.Errorf("%s: Propose stored a profile Validate refuses", name)
		}
	}
}

// Source: B4-06 design 1: approval stores who, when and a hash of the content; a later edit is proposed again.
func TestApprovalCoversExactContent(t *testing.T) {
	dir, st := openStore(t, nil)
	ps := projprofile.NewStore(st)
	if got, err := ps.Get("widget"); err != nil || got.State != projprofile.StateNone {
		t.Fatalf("a project with no record is none, got %+v %v", got, err)
	}
	if _, err := ps.Approve("widget", 1, "op"); !errors.Is(err, projprofile.ErrNoProfile) {
		t.Fatalf("approving nothing: %v", err)
	}
	v1, err := ps.Propose("widget", fullProfile(), "proposer")
	if err != nil || v1.State != projprofile.StateProposed || v1.Version != 1 || v1.Approved != nil {
		t.Fatalf("first proposal: %+v %v", v1, err)
	}
	if _, err := ps.Approve("widget", 1, " "); err == nil {
		t.Fatal("an approval must name who approved")
	}
	ok, err := ps.Approve("widget", 1, "op")
	if err != nil || ok.State != projprofile.StateApproved {
		t.Fatalf("approve: %+v %v", ok, err)
	}
	a := ok.Approved
	if a == nil || a.By != "op" || a.At == "" || a.Version != 1 || a.Hash == "" || a.Hash != fullProfile().Hash() {
		t.Fatalf("approval must store who, when and the content hash: %+v", a)
	}
	if again, err := ps.Approve("widget", 1, "someone else"); err != nil || again.Approved == nil || again.Approved.By != "op" {
		t.Fatalf("approving the approved version again keeps the first approval: %+v %v", again.Approved, err)
	}
	if _, err := ps.MarkChanged("other", "drift"); !errors.Is(err, projprofile.ErrNoProfile) {
		t.Fatalf("marking a project with no profile: %v", err)
	}
	same, err := ps.Propose("widget", fullProfile(), "proposer")
	if err != nil || same.State != projprofile.StateApproved || same.Version != 1 {
		t.Fatalf("the same content is not an edit: %+v %v", same, err)
	}

	edited := fullProfile()
	edited.Checks[0].Command = "make other"
	v2, err := ps.Propose("widget", edited, "proposer")
	if err != nil || v2.State != projprofile.StateProposed || v2.Version != 2 {
		t.Fatalf("an edit must give a new proposed version: %+v %v", v2, err)
	}
	if v2.Approved == nil || v2.Approved.Hash != a.Hash || v2.Approved.Content.Checks[0].Command != "make test-zq7" {
		t.Fatalf("the approved copy must stay as approved: %+v", v2.Approved)
	}
	if _, err := ps.Approve("widget", 1, "op"); !errors.Is(err, projprofile.ErrStaleVersion) {
		t.Fatalf("a stale version must be refused: %v", err)
	}

	changed, err := ps.MarkChanged("widget", "drift")
	if err != nil || changed.State != projprofile.StateProposed {
		t.Fatalf("a waiting proposal stays proposed: %+v %v", changed, err)
	}
	if _, err := ps.Approve("widget", 2, "op"); err != nil {
		t.Fatal(err)
	}
	changed, err = ps.MarkChanged("widget", "drift")
	if err != nil || changed.State != projprofile.StateChanged || changed.Approved.Content.Checks[0].Command != "make other" {
		t.Fatalf("an approved profile reads changed and keeps its values: %+v %v", changed, err)
	}

	reopened, err := planrecords.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	again, err := projprofile.NewStore(reopened).Get("widget")
	if err != nil || again.State != projprofile.StateChanged || again.Version != 2 || again.Approved == nil ||
		again.Approved.Hash != edited.Hash() || again.Content.Hash() != edited.Hash() {
		t.Fatalf("the record must survive a reopen: %+v %v", again, err)
	}
}

// Source: operator answer Q-A11: the profile is a record in datawatch only, sealed with the other records.
func TestProfileRecordIsSealed(t *testing.T) {
	sealer, err := planrecords.KeySealer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	var audited []string
	dir, st := openStore(t, sealer, planrecords.Options{Audit: func(action, _ string, d map[string]any) {
		audited = append(audited, action+" "+d["kind"].(string)+" "+d["actor"].(string))
	}})
	ps := projprofile.NewStore(st)
	if _, err := ps.Propose("widget", fullProfile(), "proposer"); err != nil {
		t.Fatal(err)
	}
	if _, err := ps.Approve("widget", 1, "operator-zq18"); err != nil {
		t.Fatal(err)
	}
	var files int
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, v := range []string{"host.example", "trunk-zq1", "pack-zq2", "packprofile-zq3", "overlay-zq4",
			"pull_request", "squash", "release-zq5", "check-zq6", "make test-zq7", "Makefile-zq8", "page-zq9", "run-zq10",
			"limit-zq11", "value-zq12", "share-zq13", "value-zq14", "Makefile-zq15", "hash-zq16", "commit-zq17", "operator-zq18"} {
			if bytes.Contains(raw, []byte(v)) {
				t.Errorf("%q is readable in %s", v, p)
			}
		}
		return nil
	})
	if err != nil || files != 1 {
		t.Fatalf("want one record file for the project, got %d (%v)", files, err)
	}
	want := "plan_record_created project_profile proposer,plan_record_updated project_profile operator-zq18"
	if got := strings.Join(audited, ","); got != want {
		t.Fatalf("every write is audited: %s", got)
	}
}

// Source: B4-06 design 5: a profile is changed and approved only through the project.profile operations.
func TestGeneralRecordReadsDoNotShowProfiles(t *testing.T) {
	dir, st := openStore(t, nil)
	if _, err := projprofile.NewStore(st).Propose("widget", fullProfile(), "proposer"); err != nil {
		t.Fatal(err)
	}
	reopened, err := planrecords.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]*planrecords.Store{"live": st, "reopened": reopened} {
		rec, ok := s.Profile("widget")
		if !ok {
			t.Fatalf("%s: the profile record is missing", name)
		}
		for _, f := range []planrecords.Filter{{}, {Kind: planrecords.KindProjectProfile}, {Project: "widget"}} {
			if got, total := s.List(f); len(got) != 0 || total != 0 {
				t.Errorf("%s: List(%+v) shows %d records", name, f, total)
			}
			if hits, total := s.Search("", f); len(hits) != 0 || total != 0 {
				t.Errorf("%s: Search(%+v) shows %d records", name, f, total)
			}
		}
		if hits, total := s.SearchTitles("", planrecords.TitleFilter{}); len(hits) != 0 || total != 0 {
			t.Errorf("%s: SearchTitles shows %+v", name, hits)
		}
		for _, ref := range []string{rec.ID, rec.UID, rec.Title, "project profile"} {
			if _, err := s.Get(ref); !errors.Is(err, planrecords.ErrNotFound) {
				t.Errorf("%s: Get(%q) = %v, want not found", name, ref, err)
			}
			title := "changed by the general path"
			if _, err := s.Update(ref, planrecords.Patch{Title: &title}); !errors.Is(err, planrecords.ErrNotFound) {
				t.Errorf("%s: Update(%q) = %v, want not found", name, ref, err)
			}
		}
		if s.Len() != 0 {
			t.Errorf("%s: Len = %d", name, s.Len())
		}
	}
	_, err = st.Create(planrecords.Record{Kind: planrecords.KindProjectProfile, Project: "other",
		Title: "made by the general path", State: planrecords.StateApproved})
	if err == nil {
		t.Fatal("Create must refuse a project profile")
	}
	if planrecords.ValidKind(planrecords.KindProjectProfile) {
		t.Fatal("the general kind check must not admit a project profile")
	}
}
