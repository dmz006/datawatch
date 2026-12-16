package packs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type docsProject struct {
	t   *testing.T
	dir string
}

func newDocsProject(t *testing.T, tracked map[string]string) *docsProject {
	t.Helper()
	p := &docsProject{t: t, dir: t.TempDir()}
	p.git("init", "-q")
	p.git("symbolic-ref", "HEAD", "refs/heads/main")
	p.write("main.go", "package main\n")
	for name, body := range tracked {
		p.write(name, body)
	}
	p.commit("start")
	p.git("checkout", "-q", "-b", "work")
	return p
}

func (p *docsProject) git(args ...string) {
	p.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = p.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_CEILING_DIRECTORIES="+filepath.Dir(p.dir))
	if out, err := cmd.CombinedOutput(); err != nil {
		p.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (p *docsProject) write(name, body string) {
	p.t.Helper()
	path := filepath.Join(p.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		p.t.Fatal(err)
	}
}

func (p *docsProject) commit(msg string) {
	p.t.Helper()
	p.git("add", "-A")
	p.git("commit", "-q", "-m", msg)
}

func (p *docsProject) verify(script string) (string, bool) {
	p.t.Helper()
	cmd := exec.Command("bash", script)
	cmd.Dir = p.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_CEILING_DIRECTORIES="+filepath.Dir(p.dir))
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

// Design piece 12: the built-in pack needs no document that only the datawatch repository has.
func TestBuiltinDocsSetVerification(t *testing.T) {
	pack, err := LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	script := filepath.Join(pack.Dir, "verify", "docs-set.sh")
	three := map[string]string{
		"docs/README.md":                "index\n",
		"docs/operations.md":            "operations\n",
		"docs/datawatch-definitions.md": "definitions\n",
	}

	cases := []struct {
		name    string
		tracked map[string]string
		work    func(p *docsProject)
		pass    bool
		want    []string
		not     []string
	}{
		{
			name: "own document committed, none of the three",
			work: func(p *docsProject) { p.write("docs/guide.md", "guide\n"); p.commit("docs") },
			pass: true,
		},
		{
			name: "own document untracked, none of the three",
			work: func(p *docsProject) { p.write("docs/guide.md", "guide\n") },
			pass: true,
		},
		{
			name:    "own document staged",
			tracked: map[string]string{"docs/guide.md": "guide\n"},
			work:    func(p *docsProject) { p.write("docs/guide.md", "new\n"); p.git("add", "-A") },
			pass:    true,
		},
		{
			name:    "only a deletion under docs",
			tracked: map[string]string{"docs/old.md": "old\n"},
			work:    func(p *docsProject) { p.git("rm", "-q", "docs/old.md"); p.commit("drop") },
			pass:    true,
		},
		{
			name:    "tracked file of the three emptied",
			tracked: map[string]string{"docs/operations.md": "operations\n"},
			work:    func(p *docsProject) { p.write("docs/operations.md", "") },
			want:    []string{"missing or empty file: docs/operations.md"},
			not:     []string{"docs/README.md", "docs/datawatch-definitions.md"},
		},
		{
			name:    "tracked file of the three deleted and not committed",
			tracked: three,
			work: func(p *docsProject) {
				p.write("docs/guide.md", "guide\n")
				if err := os.Remove(filepath.Join(p.dir, "docs", "README.md")); err != nil {
					p.t.Fatal(err)
				}
			},
			want: []string{"missing or empty file: docs/README.md"},
		},
		{
			name:    "tracked file of the three empty and untouched",
			tracked: map[string]string{"docs/datawatch-definitions.md": ""},
			work:    func(p *docsProject) { p.write("docs/guide.md", "guide\n") },
			want:    []string{"missing or empty file: docs/datawatch-definitions.md"},
		},
		{
			name:    "added document is empty",
			tracked: three,
			work:    func(p *docsProject) { p.write("docs/howto/new page.md", "") },
			want:    []string{"empty document: docs/howto/new page.md"},
		},
		{
			name: "committed document is empty",
			work: func(p *docsProject) { p.write("docs/new.md", ""); p.commit("docs") },
			want: []string{"empty document: docs/new.md"},
		},
		{
			name:    "changed document emptied",
			tracked: map[string]string{"docs/guide.md": "guide\n"},
			work:    func(p *docsProject) { p.write("docs/guide.md", ""); p.commit("docs") },
			want:    []string{"empty document: docs/guide.md"},
		},
		{
			name:    "no change at all",
			tracked: three,
			work:    func(p *docsProject) {},
			want:    []string{"the change touched nothing under docs/"},
		},
		{
			name:    "change outside docs only",
			tracked: three,
			work:    func(p *docsProject) { p.write("main.go", "package main // edited\n"); p.commit("code") },
			want:    []string{"the change touched nothing under docs/"},
		},
		{
			name: "docs changed on main after the branch point do not count",
			work: func(p *docsProject) {
				p.git("checkout", "-q", "main")
				p.write("docs/other.md", "someone else\n")
				p.commit("other")
				p.git("checkout", "-q", "work")
			},
			want: []string{"the change touched nothing under docs/"},
		},
		{
			name: "default branch is master",
			work: func(p *docsProject) {
				p.git("branch", "-m", "main", "master")
				p.write("docs/guide.md", "guide\n")
				p.commit("docs")
			},
			pass: true,
		},
		{
			name: "default branch named by origin/HEAD",
			work: func(p *docsProject) {
				p.git("update-ref", "refs/remotes/origin/trunk", "refs/heads/main")
				p.git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
				p.git("branch", "-D", "main")
				p.write("docs/guide.md", "guide\n")
				p.commit("docs")
			},
			pass: true,
		},
		{
			name: "work committed on main, ahead of origin",
			work: func(p *docsProject) {
				p.git("update-ref", "refs/remotes/origin/main", "refs/heads/main")
				p.git("checkout", "-q", "main")
				p.write("docs/guide.md", "guide\n")
				p.commit("docs")
			},
			pass: true,
		},
		{
			name: "repository with no commit yet",
			work: func(p *docsProject) {
				p.git("checkout", "-q", "--orphan", "fresh")
				p.git("rm", "-q", "-r", "-f", ".")
				p.write("docs/guide.md", "guide\n")
				p.git("add", "-A")
				p.git("branch", "-D", "main", "work")
			},
			pass: true,
		},
		{
			name:    "no default branch at all, tracked document edited and not committed",
			tracked: map[string]string{"docs/guide.md": "guide\n"},
			work: func(p *docsProject) {
				p.git("branch", "-m", "work", "dev")
				p.git("branch", "-D", "main")
				p.write("docs/guide.md", "edited\n")
			},
			pass: true,
		},
		{
			name:    "no default branch at all, tracked document not edited",
			tracked: map[string]string{"docs/guide.md": "guide\n"},
			work: func(p *docsProject) {
				p.git("branch", "-m", "work", "dev")
				p.git("branch", "-D", "main")
			},
			want: []string{"the change touched nothing under docs/"},
		},
		{
			name: "git-ignored file under docs is not a change",
			work: func(p *docsProject) {
				p.write(".gitignore", "docs/gen/\n")
				p.commit("ignore")
				p.write("docs/gen/x.md", "generated\n")
			},
			want: []string{"the change touched nothing under docs/"},
		},
		{
			name: "git-ignored empty file beside a real document",
			work: func(p *docsProject) {
				p.write(".gitignore", "docs/gen/\n")
				p.commit("ignore")
				p.write("docs/gen/empty.md", "")
				p.write("docs/guide.md", "guide\n")
			},
			pass: true,
		},
		{
			name: "not a git repository",
			work: func(p *docsProject) {
				if err := os.RemoveAll(filepath.Join(p.dir, ".git")); err != nil {
					p.t.Fatal(err)
				}
				p.write("docs/guide.md", "guide\n")
			},
			want: []string{"not a git repository"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newDocsProject(t, tc.tracked)
			tc.work(p)
			out, ok := p.verify(script)
			if ok != tc.pass {
				t.Fatalf("passed = %v, want %v; output:\n%s", ok, tc.pass, out)
			}
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("output does not say %q:\n%s", w, out)
				}
			}
			for _, n := range tc.not {
				if strings.Contains(out, n) {
					t.Errorf("output names %q, which this project does not track:\n%s", n, out)
				}
			}
		})
	}
}

// Design piece 12: the prompt a worker receives names the project's own documents.
func TestBuiltinDocsSetPromptNamesProjectDocuments(t *testing.T) {
	pack, err := LoadBuiltin()
	if err != nil {
		t.Fatalf("LoadBuiltin: %v", err)
	}
	for _, task := range pack.Tasks {
		if task.ID != "docs_set" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(pack.Dir, filepath.FromSlash(task.Prompt)))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "the project's documents") {
			t.Errorf("prompt does not name the project's documents:\n%s", raw)
		}
		for _, own := range []string{"operations", "glossary"} {
			if strings.Contains(string(raw), own) {
				t.Errorf("prompt names datawatch's %s document:\n%s", own, raw)
			}
		}
		return
	}
	t.Fatal("the built-in pack has no docs_set task")
}
