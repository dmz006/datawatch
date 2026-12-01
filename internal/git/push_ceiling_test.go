package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPushRunnersHonourGitCeilingDirectories(t *testing.T) {
	ctx := context.Background()
	for name, push := range map[string]func(dir string) bool{
		"to branch":      func(dir string) bool { return PushToBranch(ctx, dir, "origin", "private").Pushed },
		"work branch":    func(dir string) bool { return PushWorkBranch(ctx, dir, "origin", "private").Pushed },
		"default branch": func(dir string) bool { return PushToDefaultBranch(ctx, dir, "origin").Pushed },
		"branch ref":     func(dir string) bool { return PushBranchRef(ctx, dir, "origin", "private") == nil },
		"tag":            func(dir string) bool { return PushTag(ctx, dir, "origin", "private-tag") == nil },
	} {
		t.Run(name, func(t *testing.T) {
			bare, home := testRepo(t, ctx)
			mustGit(t, ctx, home, "checkout", "-q", "-b", "private")
			workCommit(t, ctx, home, "secret.txt", "private work")
			mustGit(t, ctx, home, "tag", "private-tag")
			proj := filepath.Join(home, "proj")
			if err := os.MkdirAll(proj, 0o700); err != nil {
				t.Fatal(err)
			}
			refs := mustGit(t, ctx, bare, "for-each-ref")
			t.Setenv("GIT_CEILING_DIRECTORIES", home)

			sent := push(proj)

			if err := os.Unsetenv("GIT_CEILING_DIRECTORIES"); err != nil {
				t.Fatal(err)
			}
			if after := mustGit(t, ctx, bare, "for-each-ref"); sent || after != refs {
				t.Errorf("sent = %v; remote refs before %q, after %q", sent, refs, after)
			}
		})
	}
}

func TestPushAndProjectCheckEnvironmentIsNotFiltered(t *testing.T) {
	names := []string{"GIT_CEILING_DIRECTORIES", "GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS"}
	for _, name := range names {
		t.Setenv(name, "x")
	}
	for runner, env := range map[string][]string{"push runner": gitEnv(), "project check": checkEnv("/m", "/p")} {
		for _, name := range names {
			if !slices.Contains(env, name+"=x") {
				t.Errorf("the %s dropped %s", runner, name)
			}
		}
	}
}
