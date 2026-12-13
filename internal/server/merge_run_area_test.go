// Source: docs/howto/merge-pipeline.md "Which folder a run happens in"; design piece 65 (work area).

package server

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/pause"
	"github.com/dmz006/datawatch/internal/workarea"
)

func areaTestAPI(t *testing.T, base, second string) *autonomous.API {
	t.Helper()
	cfg := autonomous.DefaultConfig()
	cfg.WorktreeBaseRepo = base
	m, err := autonomous.NewManager(t.TempDir(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.SetAreas(workarea.NewLocal(workarea.Lookups{
		Project: func(name string) (workarea.ProjectRecord, bool) {
			return workarea.ProjectRecord{Dir: second}, name == "second"
		},
		BaseRepo: m.MergeBaseRepo,
	}))
	return autonomous.NewAPI(m)
}

func TestMergeRunnerRunsInTheAreaOfItsProject(t *testing.T) {
	base, second := filepath.Join(t.TempDir(), "own"), t.TempDir()
	api := areaTestAPI(t, base, second)
	for project, folder := range map[string]string{"own": base, "second": second} {
		area, err := mergeArea(context.Background(), api, project)
		if err != nil {
			t.Fatalf("%s: %v", project, err)
		}
		r := newMergeRunner(api, config.MergePipelineConfig{}, area, t.TempDir(), nil)
		lookup, ok := r.Resolver.ProjectDir(project)
		if r.Dir != folder || r.Project != project || !ok || lookup != folder {
			t.Errorf("%s: run folder %q, project %q, pipeline file folder %q; want %q", project, r.Dir, r.Project, lookup, folder)
		}
	}
}

func TestMergeRunRefusesAPausedProjectFolder(t *testing.T) {
	base, second := t.TempDir(), t.TempDir()
	ps, err := pause.Open(filepath.Join(t.TempDir(), "pause.json"), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ps.Pause(pause.ScopeProject, second, "held for the test", "test"); err != nil {
		t.Fatal(err)
	}
	s := &Server{
		cfg:           &config.Config{Autonomous: config.AutonomousConfig{MergeDeployRunEnabled: true}},
		autonomousMgr: areaTestAPI(t, base, second), dataDir: t.TempDir(), pauseStore: ps,
	}
	rec := postMergeRun(s, http.MethodPost, `{"project":"second","title":"t","branches":["b"]}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "held for the test") {
		t.Fatalf("paused project folder = %d %s, want 409 with the pause message", rec.Code, rec.Body)
	}
	if rec := postMergeRun(s, http.MethodPost, `{"title":"","branches":["b"]}`); rec.Code != http.StatusOK {
		t.Fatalf("the daemon's own project = %d %s, want it not held by the other folder's pause", rec.Code, rec.Body)
	}
}

func TestMergeRunRouteRunsInTheFolderOfItsProject(t *testing.T) {
	base, second := newPostShipRepo(t), t.TempDir()
	s := &Server{
		cfg:           &config.Config{Autonomous: config.AutonomousConfig{MergeDeployRunEnabled: true}},
		autonomousMgr: areaTestAPI(t, base, second), dataDir: t.TempDir(),
	}
	rec := postMergeRun(s, http.MethodPost, `{"project":"second","title":"t","branches":["b"]}`)
	if !strings.Contains(rec.Body.String(), "not a git repository") {
		t.Fatalf("run for a project whose folder is not a repository = %d %s, want it tried in that folder", rec.Code, rec.Body)
	}
}
