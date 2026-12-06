package main

import (
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
)

// Source: docs/howto/project-automation-policy.md, a project's policy applies to its Automata.
func TestProjectPolicyIsFoundByTheAutomatonsProjectLink(t *testing.T) {
	three, seven := 3, 7
	cfg := config.DefaultConfig()
	cfg.Projects = map[string]config.ProjectConfigEntry{
		"alpha": {Dir: "/work/alpha", Policy: &config.ProjectPolicy{MaxConcurrentTasks: &three}},
		"beta":  {Dir: "/work/beta/", Policy: &config.ProjectPolicy{MaxConcurrentTasks: &seven}},
	}
	got := effectivePolicyFn(cfg)(&autonomouspkg.PRD{Project: "beta", ProjectDir: "/work/beta"})
	if got.MaxConcurrentTasks.Source != config.PolicySourceProject || got.MaxConcurrentTasks.Value != seven {
		t.Fatalf("max_concurrent_tasks = %+v, want 7 from the project tier", got.MaxConcurrentTasks)
	}
}
