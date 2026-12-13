package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/mergepipeline"
	"github.com/dmz006/datawatch/internal/workarea"
	"gopkg.in/yaml.v3"
)

// Source: docs/howto/merge-pipeline.md, the loop runs each Automaton in its project folder, and a deploy never waits for itself.
func TestSupervisorLoopPassRunsEachProjectAndNeverWaitsForItself(t *testing.T) {
	// Both fixtures need one feature commit: eligibility reads the branch in the base repository.
	t.Setenv("GIT_AUTHOR_DATE", "2026-01-01T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-01-01T00:00:00Z")
	first, second := newPostShipRepo(t), newPostShipRepo(t)
	_, mgr := liveAPIServer(t, first)
	mgr.SetAreas(workarea.NewLocal(workarea.Lookups{
		Project: func(name string) (workarea.ProjectRecord, bool) {
			return workarea.ProjectRecord{Dir: second}, name == "second"
		},
		BaseRepo: func() string { return first },
	}))
	mgr.SetProjectLinkProjectsFn(func() map[string]autonomous.ProjectLinkProject {
		return map[string]autonomous.ProjectLinkProject{"second": {Dir: second}}
	})
	marker := filepath.Join(t.TempDir(), "restarted")
	write := func(dir string, def mergepipeline.Definition) {
		raw, err := yaml.Marshal(def)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, ".datawatch"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".datawatch", "merge-pipeline.yaml"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte(".datawatch/\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	noDeploy := mergepipeline.DefaultDefinition()
	noDeploy.Steps = noDeploy.Steps[:len(noDeploy.Steps)-1]
	write(first, noDeploy)
	withDeploy := mergepipeline.DefaultDefinition()
	withDeploy.Steps[len(withDeploy.Steps)-1] = mergepipeline.Step{Name: "restart", Kind: mergepipeline.KindDeploy, Command: "touch '" + marker + "'"}
	write(second, withDeploy)

	var sel autonomous.MergeSelection
	for _, c := range []struct{ repo, project string }{{first, ""}, {second, "second"}} {
		p := selAutomaton(t, mgr, autonomous.PRDNeedsReview, "feature")
		p.Title, p.Kind = "Add the export button", "bug"
		if err := mgr.Store().SavePRD(p); err != nil {
			t.Fatal(err)
		}
		if c.project != "" {
			linked, err := mgr.SetPRDProject(p.ID, c.project)
			if err != nil {
				t.Fatal(err)
			}
			p = linked
		}
		selAccept(t, mgr, p, postShipGit(t, c.repo, "rev-parse", "feature"))
		e := mgr.MergeEligibility(context.Background(), p.ID)
		if !e.Eligible {
			t.Fatalf("fixture %q: %v", c.project, e.Reasons)
		}
		sel.Eligible = append(sel.Eligible, e)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	res, err := supervisorLoopMergeSelected(ctx, mgr, t.TempDir(),
		config.MergePipelineConfig{VersionFiles: isolateVersionFiles}, sel)
	_, statErr := os.Stat(marker)
	if err != nil || len(res.Merged) != 2 {
		t.Errorf("loop pass = %+v, %v", res, err)
	}
	if statErr != nil {
		t.Errorf("the second project's deploy step never ran")
	}
}
