package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/workarea"
)

// Source: design piece 65 (work area), second design read changes 1 and 5 and decision 4.
func TestDaemonWorkAreasReadTheRegisteredProject(t *testing.T) {
	root := t.TempDir()
	base, web, elsewhere := filepath.Join(root, "base"), filepath.Join(root, "web"), filepath.Join(root, "elsewhere")
	for _, dir := range []string{base, web, elsewhere} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(base, link); err != nil {
		t.Fatal(err)
	}

	acfg := autonomouspkg.DefaultConfig()
	acfg.WorktreeBaseRepo = base
	amgr, err := autonomouspkg.NewManager(t.TempDir(), acfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Projects: map[string]config.ProjectConfigEntry{}}
	areas := daemonWorkAreas(cfg, amgr)
	amgr.SetProjectLinkProjectsFn(func() map[string]autonomouspkg.ProjectLinkProject {
		return map[string]autonomouspkg.ProjectLinkProject{"web": {Dir: web}}
	})
	cfg.Projects["web"] = config.ProjectConfigEntry{Dir: web, Repository: "example/web", DefaultBranch: "trunk"}

	area := func(project string) workarea.Area {
		t.Helper()
		got, err := areas.ForProject(context.Background(), project)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := area("web"); got.Place.Path != web || got.Repo != "example/web" || got.Branch != "trunk" {
		t.Fatalf("second project = %+v", got)
	}
	if got := area("base"); got.Place.Path != base {
		t.Fatalf("the daemon-wide repository's own name = %+v, want %s", got, base)
	}
	if name, ok := areas.ProjectOf(context.Background(), workarea.Place{Machine: workarea.MachineLocal, Path: web}); !ok || name != "web" {
		t.Fatalf("ProjectOf = %q %v", name, ok)
	}
	prd, err := amgr.Store().CreatePRD("spec", web, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := amgr.Store().SetStories(prd.ID, []autonomouspkg.Story{{ID: "s1", Tasks: []autonomouspkg.Task{{ID: "t1"}}}}); err != nil {
		t.Fatal(err)
	}
	if got, err := areas.ForTask(context.Background(), prd.ID, "t1"); err != nil || got.Place.Path != web || got.Repo != "example/web" {
		t.Fatalf("ForTask = %+v %v", got, err)
	}

	cfg.Projects["base"] = config.ProjectConfigEntry{Dir: link}
	if fallback, ok := areas.FallsBack("base"); ok {
		t.Fatalf("a link to the same repository counted as another folder: %+v", fallback)
	}
	cfg.Projects["base"] = config.ProjectConfigEntry{Dir: elsewhere}
	if _, ok := areas.FallsBack("base"); !ok || area("base").Place.Path != base {
		t.Fatalf("another folder under the repository's name = %+v, want %s", area("base"), base)
	}
}

// Source: docs/howto/project-automation-policy.md, "How it is stored": dir: ~/projects/core-api.
func TestDaemonWorkAreasExpandATildeProjectFolder(t *testing.T) {
	home, _ := os.UserHomeDir()
	base := filepath.Join(home, "projects", "base")
	api := filepath.Join(home, "projects", "core-api")
	for _, d := range []string{base, api} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	yml := "projects:\n  core-api:\n    dir: ~/projects/core-api\n  base:\n    dir: ~/projects/base\n"
	if err := os.WriteFile(path, []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	acfg := autonomouspkg.DefaultConfig()
	acfg.WorktreeBaseRepo = base
	amgr, err := autonomouspkg.NewManager(t.TempDir(), acfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	areas := daemonWorkAreas(cfg, amgr)
	got, err := areas.ForProject(context.Background(), "core-api")
	if err != nil {
		t.Fatal(err)
	}
	if got.Place.Path != api {
		t.Errorf("core-api folder = %q, want %q", got.Place.Path, api)
	}
	if fb, ok := areas.FallsBack("base"); ok {
		t.Errorf("same folder written with ~ reported as a second folder: %+v", fb)
	}
}
