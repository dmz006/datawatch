package mergeshadow

import (
	"context"
	"slices"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

func absentCompare(t *testing.T, files map[string]string, pipeline config.MergePipelineConfig) (Comparison, []string) {
	t.Helper()
	plan := compareSamplePlan()
	landed, err := ReadLanded(context.Background(), newLandedRepo(t, files), "main", LandedQuery{
		Project: plan.Project, AutomatonID: plan.AutomatonID, Version: plan.PlannedVersion, Pipeline: pipeline,
	})
	if err != nil {
		t.Fatal(err)
	}
	c, err := Compare(plan, landed, plan.ParityIssueNeeded, matchingGates())
	if err != nil {
		t.Fatal(err)
	}
	var differ []string
	for _, d := range c.Differences {
		differ = append(differ, d.Field)
	}
	return c, differ
}

func absentWant(t *testing.T, c Comparison, differ []string, matched, notCompared int, fields ...string) {
	t.Helper()
	if c.Matched != matched || c.NotCompared != notCompared || c.Different != len(fields) || !slices.Equal(differ, fields) {
		t.Errorf("matched %d not-compared %d differ %q, want %d, %d, %q", c.Matched, c.NotCompared, differ, matched, notCompared, fields)
	}
}

// docs/howto/merge-pipeline.md: what the project does not keep is not compared.
func TestAbsentFileEachUnkeptItemIsNotCompared(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"nothing kept":                {"a.txt": "a\n"},
		"readme with no release text": {"README.md": "# P\n"},
	} {
		t.Run(name, func(t *testing.T) {
			c, differ := absentCompare(t, files, config.MergePipelineConfig{})
			absentWant(t, c, differ, 2, 4)
		})
	}
}

// docs/howto/merge-pipeline.md "Files a project does not keep": a kept file that lacks the entry still differs.
func TestAbsentFileKeptFileLackingTheEntryStillDiffers(t *testing.T) {
	files := map[string]string{
		"CHANGELOG.md":         "# Changelog\n",
		"README.md":            "**Current release: 1.0.0 (2026-01-01).**\n",
		"docs/plans/README.md": "| 1 | another |\n",
	}
	c, differ := absentCompare(t, files, config.MergePipelineConfig{VersionFiles: []string{"version.go"}})
	absentWant(t, c, differ, 2, 0, "version", "changelog_heading", "readme_line", "registry_row")
}

// docs/howto/merge-pipeline.md "Files a project does not keep": a named registry that is missing still differs.
func TestAbsentFileNamedRegistryThatIsMissingStillDiffers(t *testing.T) {
	pipeline := config.MergePipelineConfig{PostShip: config.PostShipConfig{RegistryFile: "docs/registry.md"}}
	c, differ := absentCompare(t, map[string]string{"a.txt": "a\n"}, pipeline)
	absentWant(t, c, differ, 2, 3, "registry_row")
}

// docs/howto/merge-pipeline.md "Files a project does not keep": a project that keeps everything counts as before.
func TestAbsentFileAllFourKeptCountAsBefore(t *testing.T) {
	plan := compareSamplePlan()
	files := map[string]string{
		"CHANGELOG.md":         "# Changelog\n\n" + plan.ChangelogHeading + "\n",
		"README.md":            plan.ReadmeLine + "\n",
		"docs/plans/README.md": plan.RegistryRow + "\n",
		"version.go":           "package x\n\nvar Version = \"" + plan.PlannedVersion + "\"\n",
	}
	c, differ := absentCompare(t, files, config.MergePipelineConfig{VersionFiles: []string{"version.go"}})
	absentWant(t, c, differ, 6, 0)
}
