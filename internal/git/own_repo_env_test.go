package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPushIgnoresInheritedRepositoryVariables(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"GIT_DIR", "GIT_COMMON_DIR", "GIT_NAMESPACE"} {
		for kind, push := range map[string]func(context.Context, string, string, string, ...SecretScanPolicy) PushResult{
			"to branch": PushToBranch, "work branch": PushWorkBranch,
		} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				victimBare, victim := testRepo(t, ctx)
				ownBare, own := testRepo(t, ctx)
				for _, dir := range []string{victim, own} {
					mustGit(t, ctx, dir, "checkout", "-q", "-b", "feat/x")
				}
				workCommit(t, ctx, victim, "victim.txt", "victim only")
				head := workCommit(t, ctx, own, "own.txt", "own only")

				value := filepath.Join(victim, ".git")
				if name == "GIT_NAMESPACE" {
					value = "decoy"
				}
				t.Setenv(name, value)
				res := push(ctx, own, "origin", "feat/x")
				if err := os.Unsetenv(name); err != nil {
					t.Fatal(err)
				}

				if res.Kind != "" || !res.Pushed {
					t.Fatalf("push: %+v", res)
				}
				if got := remoteRefSHA(t, ctx, ownBare, "feat/x"); got != head {
					t.Errorf("own remote branch %q, want %q", got, head)
				}
				if got := remoteRefSHA(t, ctx, victimBare, "feat/x"); got != "" {
					t.Errorf("the other repository's remote was pushed: %q", got)
				}
			})
		}
	}
}

func TestProjectCheckDoesNotInheritRepositoryVariables(t *testing.T) {
	names := []string{"GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_NAMESPACE", "GIT_CONFIG_COUNT"}
	for _, name := range names {
		t.Setenv(name, "x")
	}
	env := "\n" + strings.Join(checkEnv("/m", "/p"), "\n")
	for _, name := range names {
		if strings.Contains(env, "\n"+name+"=") {
			t.Errorf("the project check inherits %s", name)
		}
	}
}
