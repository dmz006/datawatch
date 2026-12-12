package autonomous

import (
	"os"
	"path/filepath"
	"testing"
)

// Source: docs/howto/project-automation-policy.md, a project's policy applies to its Automata.
func TestProjectPolicyIsFoundByTheAutomatonsProjectLink(t *testing.T) {
	e := newLinkBackfillEnv(t)
	sub := filepath.Join(e.repo, "internal", "x")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	linked := func(title, dir, link string) *PRD {
		p := e.prd(t, title, dir)
		p.Project = link
		if err := e.m.Store().SavePRD(p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	check := func(t *testing.T, p *PRD, wantProject, wantSource string) {
		t.Helper()
		if got, src := e.m.EffectiveProjectOf(p); got != wantProject || src != wantSource {
			t.Fatalf("project = %q from %q, want %q from %q", got, src, wantProject, wantSource)
		}
	}
	t.Run("the link wins over a directory that names another project", func(t *testing.T) {
		check(t, linked("link", e.other, "datawatch"), "datawatch", ProjectSourceLink)
	})
	t.Run("a link naming no configured project falls to the directory", func(t *testing.T) {
		check(t, linked("unknown", e.other, "nope"), "other", ProjectSourceDirectory)
	})
	t.Run("a git worktree belongs to its repository's project", func(t *testing.T) {
		check(t, e.prd(t, "worktree", e.worktree), "datawatch", ProjectSourceDirectory)
	})
	t.Run("a subdirectory belongs to its repository's project", func(t *testing.T) {
		check(t, e.prd(t, "subdir", sub), "datawatch", ProjectSourceDirectory)
	})
	t.Run("the link of the Automation holding it applies", func(t *testing.T) {
		member := e.prd(t, "member", e.other)
		if _, err := e.m.AutomationStore().Create(&Automation{
			Name: "held", Project: "datawatch",
			Members: []AutomationMember{{PRDID: member.ID, Kind: "prd"}},
		}); err != nil {
			t.Fatal(err)
		}
		check(t, member, "datawatch", ProjectSourceAutomation)
	})
	t.Run("a child takes the link of its parent", func(t *testing.T) {
		parent := linked("parent", e.other, "datawatch")
		child := e.prd(t, "child", e.other)
		child.ParentPRDID = parent.ID
		if err := e.m.Store().SavePRD(child); err != nil {
			t.Fatal(err)
		}
		check(t, child, "datawatch", ProjectSourceParent)
	})
	t.Run("no link and no matching directory belongs to no project", func(t *testing.T) {
		check(t, e.prd(t, "stray", t.TempDir()), "", ProjectSourceNone)
	})
}
