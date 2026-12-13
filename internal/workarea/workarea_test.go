package workarea

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type fakeDaemon struct {
	projects map[string]ProjectRecord
	base     string
	tasks    map[string]TaskPlace
	dirs     map[string]string
	// links stands in for two spellings of one folder (a link and its target).
	links map[string]string
}

func (f *fakeDaemon) lookups() Lookups {
	return Lookups{
		Project: func(name string) (ProjectRecord, bool) {
			r, ok := f.projects[name]
			return r, ok
		},
		BaseRepo: func() string { return f.base },
		Task: func(prdID, taskID string) (TaskPlace, bool) {
			t, ok := f.tasks[prdID+"/"+taskID]
			return t, ok
		},
		ProjectOfDir: func(dir string) (string, bool) {
			p, ok := f.dirs[dir]
			return p, ok
		},
		SameFolder: func(a, b string) bool { return f.resolve(a) == f.resolve(b) },
	}
}

func (f *fakeDaemon) resolve(p string) string {
	if t, ok := f.links[p]; ok {
		return t
	}
	return p
}

// Source: design piece 65 (work area), second design read changes 1, 2 and 4 and decision 4.
func TestForProjectAnswers(t *testing.T) {
	record := func(dir string) ProjectRecord {
		return ProjectRecord{Dir: dir, Repository: "example/app", DefaultBranch: "trunk"}
	}
	area := func(project, path, repo, branch string) Area {
		return Area{Project: project, Repo: repo, Branch: branch, Place: Place{Machine: MachineLocal, Path: path}}
	}
	cases := []struct {
		name    string
		daemon  fakeDaemon
		project string
		want    Area
		wantErr string
	}{
		{
			name:    "registered folder",
			daemon:  fakeDaemon{base: "/src/base", projects: map[string]ProjectRecord{"app": record("/src/app")}},
			project: "app",
			want:    area("app", "/src/app", "example/app", "trunk"),
		},
		{
			name:    "registered folder with no daemon-wide repository",
			daemon:  fakeDaemon{projects: map[string]ProjectRecord{"app": record("/src/app")}},
			project: "app",
			want:    area("app", "/src/app", "example/app", "trunk"),
		},
		{
			name:    "daemon-wide repository's own name registered with another folder",
			daemon:  fakeDaemon{base: "/src/base", projects: map[string]ProjectRecord{"base": record("/other/base")}},
			project: "base",
			want:    area("base", "/src/base", "example/app", "trunk"),
		},
		{
			name: "daemon-wide repository's own name registered with the same folder spelled another way",
			daemon: fakeDaemon{base: "/src/base", projects: map[string]ProjectRecord{"base": record("/link/base")},
				links: map[string]string{"/link/base": "/src/base"}},
			project: "base",
			want:    area("base", "/link/base", "example/app", "trunk"),
		},
		{
			name:    "no record and a daemon-wide repository",
			daemon:  fakeDaemon{base: "/src/base"},
			project: "app",
			want:    area("app", "/src/base", "", ""),
		},
		{
			name:    "record without a folder and a daemon-wide repository",
			daemon:  fakeDaemon{base: "/src/base", projects: map[string]ProjectRecord{"app": record("")}},
			project: "app",
			want:    area("app", "/src/base", "example/app", "trunk"),
		},
		{
			name:    "neither",
			daemon:  fakeDaemon{},
			project: "app",
			wantErr: `"app"`,
		},
		{
			name:    "empty name",
			daemon:  fakeDaemon{base: "/src/base"},
			project: "",
			wantErr: "no project name",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var areas Areas = NewLocal(c.daemon.lookups())
			got, err := areas.ForProject(context.Background(), c.project)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("error = %v, want one containing %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Fatalf("area = %+v, want %+v", got, c.want)
			}
		})
	}

	t.Run("settings are asked on every call", func(t *testing.T) {
		d := &fakeDaemon{base: "/src/base"}
		l := NewLocal(d.lookups())
		for _, base := range []string{"/src/base", "/src/moved"} {
			d.base = base
			got, err := l.ForProject(context.Background(), "app")
			if err != nil || got.Place.Path != base {
				t.Fatalf("path = %q, %v, want %q", got.Place.Path, err, base)
			}
		}
	})

	t.Run("only the daemon-wide repository handed in", func(t *testing.T) {
		l := NewLocal(Lookups{BaseRepo: func() string { return "/src/base" }})
		got, err := l.ForProject(context.Background(), "base")
		if err != nil || got != area("base", "/src/base", "", "") {
			t.Fatalf("area = %+v, %v", got, err)
		}
		if _, err := l.ForTask(context.Background(), "a1", "t1"); err == nil {
			t.Fatal("a task was answered without a task lookup")
		}
		if p, ok := l.ProjectOf(context.Background(), Place{Machine: MachineLocal, Path: "/src/base"}); ok {
			t.Fatalf("project %q answered without a folder lookup", p)
		}
	})
}

// Source: design piece 65 (work area), second design read change 2.
func TestForTaskAnswers(t *testing.T) {
	d := &fakeDaemon{
		projects: map[string]ProjectRecord{"app": {Dir: "/src/app", Repository: "example/app", DefaultBranch: "trunk"}},
		tasks: map[string]TaskPlace{
			"a1/t1": {Dir: "/work/t1", Branch: "feature/a1", Project: "app"},
			"a1/t2": {Dir: "/work/t2"},
			"a1/t3": {Branch: "feature/a1", Project: "app"},
		},
		dirs: map[string]string{"/src/app": "app"},
	}
	l := NewLocal(d.lookups())
	ctx := context.Background()

	got, err := l.ForTask(ctx, "a1", "t1")
	want := Area{Project: "app", Repo: "example/app", Branch: "feature/a1", Place: Place{Machine: MachineLocal, Path: "/work/t1"}}
	if err != nil || got != want {
		t.Fatalf("area = %+v, %v, want %+v", got, err, want)
	}
	got, err = l.ForTask(ctx, "a1", "t2")
	want = Area{Place: Place{Machine: MachineLocal, Path: "/work/t2"}}
	if err != nil || got != want {
		t.Fatalf("area without a project = %+v, %v, want %+v", got, err, want)
	}
	for _, task := range []string{"t3", "t9"} {
		_, err := l.ForTask(ctx, "a1", task)
		if err == nil || !strings.Contains(err.Error(), `"a1"`) || !strings.Contains(err.Error(), strconv.Quote(task)) {
			t.Fatalf("task %s: error = %v, want one naming both ids", task, err)
		}
	}

	if p, ok := l.ProjectOf(ctx, Place{Machine: MachineLocal, Path: "/src/app"}); !ok || p != "app" {
		t.Fatalf("ProjectOf local = %q, %v", p, ok)
	}
	for _, machine := range []string{"", "elsewhere"} {
		if p, ok := l.ProjectOf(ctx, Place{Machine: machine, Path: "/src/app"}); ok {
			t.Fatalf("ProjectOf machine %q answered %q", machine, p)
		}
	}
}

// Source: second design read decision 4 and change 4: the fallback stays and is seen, by project.
func TestFallbacksAreRemembered(t *testing.T) {
	d := &fakeDaemon{base: "/src/base", projects: map[string]ProjectRecord{
		"base": {Dir: "/other/base"},
		"own":  {Dir: "/src/own"},
	}}
	l := NewLocal(d.lookups())
	ctx := context.Background()
	exception := Fallback{Project: "base", ProjectDir: "/other/base", Repo: "/src/base"}
	alpha := Fallback{Project: "alpha", Repo: "/src/base"}
	zulu := Fallback{Project: "zulu", Repo: "/src/base"}
	expect := func(step string, want ...Fallback) {
		t.Helper()
		got := l.Fallbacks()
		if len(got) == 0 && len(want) == 0 {
			return
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: Fallbacks() = %+v, want %+v", step, got, want)
		}
	}
	ask := func(names ...string) {
		t.Helper()
		for _, n := range names {
			if _, err := l.ForProject(ctx, n); err != nil {
				t.Fatal(err)
			}
		}
	}

	expect("nothing asked", exception)
	if got, ok := l.FallsBack("alpha"); !ok || got != alpha {
		t.Fatalf("FallsBack(alpha) = %+v, %v", got, ok)
	}
	expect("FallsBack alone is not an answer", exception)

	ask("zulu", "alpha", "own", "zulu", "base")
	expect("asked", alpha, exception, zulu)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = l.ForProject(ctx, "alpha")
			_ = l.Fallbacks()
		}()
	}
	wg.Wait()

	d.projects["alpha"] = ProjectRecord{Dir: "/src/alpha"}
	d.projects["base"] = ProjectRecord{Dir: "/src/base"}
	expect("two got folders of their own", zulu)
	for _, name := range []string{"alpha", "base", "own", ""} {
		if got, ok := l.FallsBack(name); ok {
			t.Fatalf("FallsBack(%q) = %+v, want none", name, got)
		}
	}

	delete(d.projects, "base")
	if got, ok := l.FallsBack("base"); ok {
		t.Fatalf("the daemon-wide repository's own name with no record = %+v, want none", got)
	}

	d.base = ""
	expect("no daemon-wide repository")
}

// Source: second design read change 1: the package imports no datawatch package; paths are asked of lookups.
func TestWorkareaImportsNoDatawatchPackageAndReadsNoPath(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	parsed := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsed++
		filepathName := ""
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case strings.HasPrefix(path, "github.com/dmz006/datawatch/"), path == "os", path == "os/exec", path == "io/fs":
				t.Errorf("%s imports %s", name, path)
			case path == "path/filepath":
				filepathName = filepath.Base(path)
				if imp.Name != nil {
					filepathName = imp.Name.Name
				}
				if filepathName == "." {
					t.Errorf("%s dot-imports path/filepath", name)
				}
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok && filepathName != "" && x.Name == filepathName {
				switch sel.Sel.Name {
				case "EvalSymlinks", "Walk", "WalkDir", "Glob", "Abs":
					t.Errorf("%s uses filepath.%s", name, sel.Sel.Name)
				}
			}
			return true
		})
	}
	if parsed == 0 {
		t.Fatal("no source file of the package was parsed")
	}
}
