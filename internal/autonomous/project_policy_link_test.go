package autonomous

import (
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// Source: docs/howto/project-automation-policy.md, a project's policy applies to its Automata.
func TestProjectPolicyIsFoundByTheAutomatonsProjectLink(t *testing.T) {
	three, seven := 3, 7
	projects := map[string]config.ProjectConfigEntry{
		"alpha": {Dir: "/work/alpha", Policy: &config.ProjectPolicy{MaxConcurrentTasks: &three}},
		"beta":  {Dir: "/work/beta/", Policy: &config.ProjectPolicy{MaxConcurrentTasks: &seven}},
	}
	t.Run("the link finds the project whose directory is written another way", func(t *testing.T) {
		got := ProjectPolicyFor(projects, &PRD{Project: "beta", ProjectDir: "/work/beta"})
		if got == nil || got.MaxConcurrentTasks == nil || *got.MaxConcurrentTasks != seven {
			t.Fatalf("policy for link beta = %+v, want max_concurrent_tasks 7", got)
		}
	})
	t.Run("the link wins over a directory that names another project", func(t *testing.T) {
		got := ProjectPolicyFor(projects, &PRD{Project: "beta", ProjectDir: "/work/alpha"})
		if got == nil || got.MaxConcurrentTasks == nil || *got.MaxConcurrentTasks != seven {
			t.Fatalf("policy for link beta = %+v, want max_concurrent_tasks 7", got)
		}
	})
	t.Run("with no link the cleaned directory finds the project", func(t *testing.T) {
		got := ProjectPolicyFor(projects, &PRD{ProjectDir: "/work/beta"})
		if got == nil || got.MaxConcurrentTasks == nil || *got.MaxConcurrentTasks != seven {
			t.Fatalf("policy for dir /work/beta = %+v, want max_concurrent_tasks 7", got)
		}
	})
}
