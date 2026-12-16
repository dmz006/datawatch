package gitguard

// Source for every test here: portability theme T05, a folder named build or model that the repository tracks is source.

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func repoTracking(t *testing.T, tracked ...string) string {
	t.Helper()
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	writeFile(t, repo, "README.md")
	for _, f := range tracked {
		writeFile(t, repo, f)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "fixture")
	return repo
}

func wantKept(t *testing.T, p Policy, dir string, files ...string) {
	t.Helper()
	kept, skipped := p.Keep(dir, files)
	if !reflect.DeepEqual(kept, files) || len(skipped) != 0 {
		t.Fatalf("kept=%v skipped=%v, want all of %v kept", kept, skipped, files)
	}
}

func wantSkipped(t *testing.T, p Policy, dir, reason string, files ...string) {
	t.Helper()
	kept, skipped := p.Keep(dir, files)
	var want []Skip
	for _, f := range files {
		want = append(want, Skip{File: f, Reason: reason})
	}
	if len(kept) != 0 || !reflect.DeepEqual(skipped, want) {
		t.Fatalf("kept=%v skipped=%v, want %v", kept, skipped, want)
	}
}

func TestKeepFilesInATrackedListedFolder(t *testing.T) {
	for _, name := range []string{"go", "snap", "model", "models", "build", "dist", "out", "target"} {
		t.Run(name, func(t *testing.T) {
			repo := repoTracking(t, name+"/existing.go", "pkg/"+name+"/existing.go")
			wantKept(t, Default, repo,
				name+"/existing.go",
				writeFile(t, repo, name+"/new.go"),
				writeFile(t, repo, "pkg/"+name+"/newsub/deep.go"),
			)
		})
	}
}

func TestKeepTrackedFolderWhoseNameLooksLikePathspecMagic(t *testing.T) {
	repo := repoTracking(t, ":pkg/build/existing.go")
	wantKept(t, Default, repo, writeFile(t, repo, ":pkg/build/new.go"))
}

func TestKeepAbsolutePathInATrackedListedFolder(t *testing.T) {
	repo := repoTracking(t, "build/existing.go")
	wantKept(t, Default, repo, filepath.Join(repo, writeFile(t, repo, "build/new.go")))
}

func TestKeepTrackedFolderWhenTheProjectFolderIsALink(t *testing.T) {
	repo := repoTracking(t, "build/existing.go")
	link := filepath.Join(t.TempDir(), "project")
	if err := os.Symlink(repo, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("existing.go", filepath.Join(repo, "build", "alias.go")); err != nil {
		t.Fatal(err)
	}
	wantKept(t, Default, link, writeFile(t, repo, "build/new.go"), "build/alias.go")
}

func TestKeepTrackedFolderFromASubfolderOfTheRepository(t *testing.T) {
	repo := repoTracking(t, "svc/build/existing.go")
	svc := filepath.Join(repo, "svc")
	wantKept(t, Default, svc, writeFile(t, svc, "build/new.go"))
}

func TestKeepSkipsBuildOutputInAnUntrackedListedFolder(t *testing.T) {
	cases := map[string]struct {
		tracked []string
		file    string
	}{
		"nothing tracked there":           {nil, "build/app.js"},
		"same name tracked elsewhere":     {[]string{"tools/build/main.go"}, "build/app.js"},
		"inner listed folder not tracked": {[]string{"build/Dockerfile"}, "build/dist/app.js"},
		"outer listed folder not tracked": {[]string{"README2.md"}, "out/build/app.js"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			repo := repoTracking(t, c.tracked...)
			wantSkipped(t, Default, repo, "ignore-dir", writeFile(t, repo, c.file))
		})
	}
}

func TestKeepSkipsAFolderThatReplacedATrackedFileOfThatName(t *testing.T) {
	repo := repoTracking(t, "build")
	if err := os.Remove(filepath.Join(repo, "build")); err != nil {
		t.Fatal(err)
	}
	wantSkipped(t, Default, repo, "ignore-dir", writeFile(t, repo, "build/app.js"))
}

func TestKeepNeverKeepsACacheFolder(t *testing.T) {
	for _, name := range []string{".cache", ".ollama", ".gradle", ".android", "node_modules"} {
		t.Run(name, func(t *testing.T) {
			repo := repoTracking(t, name+"/existing.txt", "build/"+name+"/existing.txt")
			wantSkipped(t, Default, repo, "ignore-dir",
				name+"/existing.txt",
				writeFile(t, repo, name+"/new.txt"),
				writeFile(t, repo, "build/"+name+"/new.txt"),
			)
		})
	}
}

func TestKeepSizeAndPatternStillApplyInATrackedListedFolder(t *testing.T) {
	repo := repoTracking(t, "model/existing.go")
	wantSkipped(t, Default, repo, "size", sparseFile(t, repo, "model/table.csv", Default.MaxFileBytes+1))
	wantSkipped(t, Default, repo, "pattern", writeFile(t, repo, "model/weights.gguf"))
}

func TestKeepSkipsAListedDirectoryCandidate(t *testing.T) {
	repo := repoTracking(t, "build/existing.go")
	wantSkipped(t, Default, repo, "ignore-dir", "build")
}

func TestKeepSkipsWhenThePathCannotBePlacedUnderTheRoot(t *testing.T) {
	folders := &trackedFolders{root: "relative"}
	if folders.allow(Default.IgnoreDirs, filepath.Join(t.TempDir(), "build", "app.js")) {
		t.Fatal("a path that has no place under the root was allowed")
	}
}

func TestKeepOutsideARepositoryIsUnchanged(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	wantSkipped(t, Default, dir, "ignore-dir", writeFile(t, dir, "build/app.js"))
}

func stubGit(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestKeepAsksGitOncePerListedFolder(t *testing.T) {
	repo := repoTracking(t, "build/existing.go", "model/existing.go")
	files := []string{
		writeFile(t, repo, "build/a.go"),
		writeFile(t, repo, "build/b.go"),
		writeFile(t, repo, "build/sub/c.go"),
		writeFile(t, repo, "model/d.go"),
		writeFile(t, repo, "model/e.go"),
		writeFile(t, repo, "plain/f.go"),
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("STUB_CALLS", calls)
	t.Setenv("STUB_REAL_GIT", realGit)
	stubGit(t, `echo "$@" >> "$STUB_CALLS"; exec "$STUB_REAL_GIT" "$@"`)
	wantKept(t, Default, repo, files...)
	got, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(got), "\n"); n != 2 {
		t.Fatalf("git was run %d times for two listed folders:\n%s", n, got)
	}
}

// Stand-in: a git that never answers. A real hung git (dead network mount) is the later real case.
func TestKeepGitQuestionIsBoundedByThePolicyTimeout(t *testing.T) {
	repo := t.TempDir()
	rel := writeFile(t, repo, "build/app.js")
	stubGit(t, "exec tail -f /dev/null")
	p := Default
	p.AddTimeout = 200 * time.Millisecond
	started := time.Now()
	wantSkipped(t, p, repo, "ignore-dir", rel)
	if took := time.Since(started); took < p.AddTimeout {
		t.Fatalf("Keep returned after %s: git was not asked and waited for", took)
	}
}
