package pipeline

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func scopePlanFor(t *testing.T, repo, project, scope string, files ...string) GateScopePlan {
	t.Helper()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	for _, f := range files {
		full := filepath.Join(repo, f)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		body := "x\n"
		if filepath.Base(f) == "go.mod" {
			body = "module example.com/scoped\n\ngo 1.21\n"
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return PlanGateScope(NewGateScopeListRunner(), GateScopeRequest{
		Dir: filepath.Join(repo, project), Scope: scope, SmokePatterns: []string{"./..."},
	})
}

func requireFullForNoModule(t *testing.T, plan GateScopePlan) {
	t.Helper()
	if !plan.Full || plan.NothingToRun {
		t.Fatalf("want the full test command to run, got %+v", plan)
	}
	if !strings.Contains(plan.FallbackReason, "no go.mod") || plan.FullReason != plan.FallbackReason {
		t.Fatalf("want the missing go.mod recorded as the fallback reason, got full_reason=%q fallback_reason=%q", plan.FullReason, plan.FallbackReason)
	}
}

// Source: docs/howto/quality-gate-scope.md, "What the three scopes do": with no go.mod, both scoped values run the full configured test command.
func TestGateScopeProjectThatIsNotGoRunsFull(t *testing.T) {
	for name, files := range map[string][]string{
		"python": {"app/main.py", "pyproject.toml"},
		"js":     {"src/index.js", "package.json"},
		"rust":   {"src/lib.rs", "Cargo.toml"},
		"docs":   {"README.md"},
	} {
		for _, scope := range []string{GateScopeTouched, GateScopeTouchedPlusSmoke} {
			t.Run(name+"/"+scope, func(t *testing.T) {
				requireFullForNoModule(t, scopePlanFor(t, t.TempDir(), "", scope, files...))
			})
		}
	}
}

// Source: docs/howto/quality-gate-scope.md, "What the three scopes do": a go.mod counts when it is above a changed file.
func TestGateScopeModuleElsewhereInTheProjectRunsFull(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git", "info"), 0o750); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "info", "exclude"), []byte("tool/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	requireFullForNoModule(t, scopePlanFor(t, repo, "", GateScopeTouched, "tool/go.mod", "app/main.py"))
}

// Source: docs/howto/quality-gate-scope.md, "What the three scopes do": a project with a go.mod in its folder is scoped by Go package.
func TestGateScopeModuleAtTheProjectRootStaysScoped(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git", "info"), 0o750); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "info", "exclude"), []byte("go.mod\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := scopePlanFor(t, repo, "", GateScopeTouched, "go.mod", "docs/notes.md")
	if plan.Full || !plan.NothingToRun {
		t.Fatalf("a Go project with a docs-only change must stay scoped, got %+v", plan)
	}
}

// Source: docs/howto/quality-gate-scope.md, "What the three scopes do": a go.mod above a changed file makes it a Go project.
func TestGateScopeModuleAboveAChangedFileStaysScoped(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git", "info"), 0o750); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "info", "exclude"), []byte("go.mod\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := scopePlanFor(t, repo, "", GateScopeTouched, "svc/go.mod", "svc/docs/notes.md")
	if plan.Full || !plan.NothingToRun {
		t.Fatalf("a change below a module must stay scoped, got %+v", plan)
	}
}

// Source: docs/howto/quality-gate-scope.md, "What the three scopes do": a go.mod above the project folder counts, up to the repository root.
func TestGateScopeProjectFolderInsideAModuleStaysScoped(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "web"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/outer\n\ngo 1.21\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := scopePlanFor(t, repo, "web", GateScopeTouched, "web/index.html")
	if plan.Full || !plan.NothingToRun {
		t.Fatalf("a project folder inside a module must stay scoped, got %+v", plan)
	}
}

// Source: docs/howto/quality-gate-scope.md, "What the three scopes do": the search for a go.mod stops at the repository root.
func TestGateScopeModuleOutsideTheRepositoryDoesNotCount(t *testing.T) {
	outer := t.TempDir()
	if err := os.WriteFile(filepath.Join(outer, "go.mod"), []byte("module example.com/unrelated\n\ngo 1.21\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	requireFullForNoModule(t, scopePlanFor(t, filepath.Join(outer, "py"), "", GateScopeTouched, "app.py"))
}

// Source: docs/howto/quality-gate-scope.md, "What the three scopes do": with no go.mod anywhere above it, a folder is not a Go project.
func TestGateScopeModuleSearchEndsAtTheFilesystemRoot(t *testing.T) {
	if (gateScopeListRunner{}).hasGoModule(string(filepath.Separator), nil) {
		t.Fatal("found a go.mod for the filesystem root")
	}
}

// Source: docs/howto/quality-gate-scope.md, "What the three scopes do": a go.mod in the project folder is enough, with no changed file at all.
func TestGateScopeModuleAtTheRootWithNoChangesStaysScoped(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git", "info"), 0o750); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "info", "exclude"), []byte("go.mod\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := scopePlanFor(t, repo, "", GateScopeTouched, "go.mod")
	if plan.Full || !plan.NothingToRun || plan.ChangedFilesTotal != 0 {
		t.Fatalf("a Go project with no changes must stay scoped, got %+v", plan)
	}
}

// Source: docs/howto/quality-gate-scope.md, "What the three scopes do": a go.mod above the project folder counts, however the folder is written.
func TestGateScopeModuleAboveARelativeProjectFolder(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "web"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/outer\n\ngo 1.21\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(repo, "web"))
	if !(gateScopeListRunner{}).hasGoModule(".", nil) {
		t.Fatal("the go.mod one folder up was not found from a relative path")
	}
}
