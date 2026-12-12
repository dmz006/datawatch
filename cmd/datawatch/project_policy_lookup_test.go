package main

import (
	"os"
	"path/filepath"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
)

// Source: docs/howto/project-automation-policy.md, a project's policy applies to its Automata.
func TestProjectPolicyIsFoundByTheAutomatonsProjectLink(t *testing.T) {
	three, seven := 3, 7
	root := t.TempDir()
	alpha := filepath.Join(root, "alpha")
	beta := filepath.Join(root, "beta")
	if err := os.MkdirAll(filepath.Join(beta, ".git", "worktrees", "wt"), 0o755); err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(root, "wt")
	if err := os.MkdirAll(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	gitdir := "gitdir: " + filepath.Join(beta, ".git", "worktrees", "wt") + "\n"
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte(gitdir), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.Projects = map[string]config.ProjectConfigEntry{
		"alpha": {Dir: alpha, Policy: &config.ProjectPolicy{MaxConcurrentTasks: &three}},
		"beta":  {Dir: beta, Policy: &config.ProjectPolicy{MaxConcurrentTasks: &seven}},
	}
	m, err := autonomouspkg.NewManager(t.TempDir(), autonomouspkg.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	m.SetProjectLinkProjectsFn(func() map[string]autonomouspkg.ProjectLinkProject {
		out := map[string]autonomouspkg.ProjectLinkProject{}
		for name, p := range cfg.Projects {
			out[name] = autonomouspkg.ProjectLinkProject{Dir: p.Dir}
		}
		return out
	})
	policy := effectivePolicyFn(cfg, m.EffectiveProjectOf)
	cases := []struct {
		name string
		prd  *autonomouspkg.PRD
		want int
	}{
		{"the link wins over a directory that names another project", &autonomouspkg.PRD{Project: "beta", ProjectDir: alpha}, seven},
		{"a git worktree of the project's repository", &autonomouspkg.PRD{ProjectDir: worktree}, seven},
		{"the directory written with a trailing slash", &autonomouspkg.PRD{ProjectDir: beta + "/"}, seven},
		{"a link naming an unknown project finds it by directory", &autonomouspkg.PRD{Project: "nope", ProjectDir: beta}, seven},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := policy(c.prd).MaxConcurrentTasks
			if got.Source != config.PolicySourceProject || got.Value != c.want {
				t.Fatalf("max_concurrent_tasks = %+v, want %d from the project tier", got, c.want)
			}
		})
	}
	t.Run("an Automaton in no project gets the daemon value", func(t *testing.T) {
		got := policy(&autonomouspkg.PRD{ProjectDir: filepath.Join(root, "other")}).MaxConcurrentTasks
		if got.Source == config.PolicySourceProject {
			t.Fatalf("max_concurrent_tasks = %+v, want the daemon tier", got)
		}
	})
}
