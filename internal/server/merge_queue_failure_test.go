package server

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/git"
	"github.com/dmz006/datawatch/internal/mergepipeline"
)

func mqfGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func mqfCommit(t *testing.T, dir, rel, body string, extra ...string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	mqfGit(t, dir, "add", "-A")
	mqfGit(t, dir, append([]string{"commit", "-q", "-m", "change " + rel}, extra...)...)
}

type mqfRepo struct{ dir, notes string }

func newMqfRepo(t *testing.T, mainFiles map[string]string) mqfRepo {
	t.Helper()
	dir := t.TempDir()
	mqfGit(t, dir, "init", "-q", "-b", "main")
	mqfGit(t, dir, "config", "user.email", "t@example.invalid")
	mqfGit(t, dir, "config", "user.name", "Test")
	mqfGit(t, dir, "config", "commit.gpgsign", "false")
	mqfCommit(t, dir, "shared.txt", "line one\n")
	for rel, body := range mainFiles {
		mqfCommit(t, dir, rel, body)
	}
	mqfGit(t, dir, "checkout", "-q", "-b", "feature")
	mqfCommit(t, dir, "feature.txt", "new\n")
	mqfGit(t, dir, "checkout", "-q", "main")
	bare := filepath.Join(t.TempDir(), "remote.git")
	mqfGit(t, dir, "init", "--bare", "-q", "-b", "main", bare)
	mqfGit(t, dir, "remote", "add", "origin", bare)
	mqfGit(t, dir, "push", "-q", "origin", "main")
	return mqfRepo{dir: dir, notes: t.TempDir()}
}

func (m mqfRepo) onFeature(t *testing.T, rel, body string, extra ...string) {
	t.Helper()
	mqfGit(t, m.dir, "checkout", "-q", "feature")
	mqfCommit(t, m.dir, rel, body, extra...)
	mqfGit(t, m.dir, "checkout", "-q", "main")
}

var (
	mqfRefresh = mergepipeline.Step{Name: "refresh", Kind: mergepipeline.KindCustom, Action: mergepipeline.ActionRebaseOntoMain}
	mqfMerge   = mergepipeline.Step{Name: "merge", Kind: mergepipeline.KindShip, Action: mergepipeline.ActionMergeBranches}
	mqfPush    = mergepipeline.Step{Name: "push", Kind: mergepipeline.KindShip, Action: mergepipeline.ActionPushRelease}
)

func mqfCheck(command string) mergepipeline.Step {
	return mergepipeline.Step{Name: "unit tests", Kind: mergepipeline.KindTest, Command: command}
}

func (m mqfRepo) runner(t *testing.T, steps ...mergepipeline.Step) *mergepipeline.Runner {
	t.Helper()
	records, err := mergepipeline.NewRecordStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) == 0 {
		steps = []mergepipeline.Step{mqfRefresh, mqfMerge, mqfPush}
	}
	if _, err := records.Set("p", mergepipeline.Definition{Steps: steps}); err != nil {
		t.Fatal(err)
	}
	questions, err := autonomous.NewQuestionStore(filepath.Join(t.TempDir(), "questions.json"))
	if err != nil {
		t.Fatal(err)
	}
	return &mergepipeline.Runner{
		Dir: m.dir, Project: "p", Resolver: &mergepipeline.Resolver{Records: records}, Questions: questions,
		Ship: mergepipeline.ExecShipRunner{}, Isolate: true, ScratchRoot: t.TempDir(),
	}
}

func mqfRun(ctx context.Context, r *mergepipeline.Runner) (mergepipeline.RunResult, error) {
	return r.Run(ctx, mergepipeline.RunRequest{Title: "Add the feature", Branches: []string{"feature"}})
}

type silentPush struct{ mergepipeline.ExecShipRunner }

func (silentPush) PushCommit(context.Context, string, string, string, string) error { return nil }

type mqfMovingMain struct {
	mergepipeline.ExecShipRunner
	once *sync.Once
	move func()
}

func (s mqfMovingMain) PushCommit(ctx context.Context, dir, commit, branch, tag string) error {
	s.once.Do(s.move)
	return s.ExecShipRunner.PushCommit(ctx, dir, commit, branch, tag)
}

type heldLock struct{}

func (heldLock) Acquire(string, autonomous.MergeLockHolder) (autonomous.MergeLockStatus, error) {
	return autonomous.MergeLockStatus{RunID: "run-other", AutomatonID: "a2"}, errors.New("the repository is locked")
}
func (heldLock) Release(string, string) error { return nil }

type mqfStaleSelection struct{}

func (mqfStaleSelection) SelectMergeRun(context.Context, []string, string) (autonomous.MergeSelectionEntry, error) {
	return autonomous.MergeSelectionEntry{AutomatonID: "a1", Eligible: true, Branch: "feature", Tip: strings.Repeat("1", 40)}, nil
}

func mqfVersionRepo(t *testing.T) mqfRepo {
	t.Helper()
	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "check-merge-version.sh"))
	if err != nil {
		t.Fatal(err)
	}
	version := "package x\n\nvar Version = \"1.2.3\"\n"
	return newMqfRepo(t, map[string]string{
		"cmd/datawatch/main.go": version, "internal/server/api.go": version, "scripts/check-merge-version.sh": string(script),
	})
}

var mqfVersionCheck = mergepipeline.Step{Name: "versions", Kind: mergepipeline.KindCustom, Action: mergepipeline.ActionCheckBranchVersions}

// Source: the landing queue design, "two kinds of failure, and only one of them sends the Automaton back".
func TestRunFailureKindPerCause(t *testing.T) {
	git.SetDaemonScanPolicy(func() git.SecretScanPolicy { return git.SecretScanPolicy{Mode: git.ScanEnforce} })
	t.Cleanup(func() { git.SetDaemonScanPolicy(nil) })
	ctx := context.Background()

	rows := []struct {
		cause string
		want  mergeFailureKind
		run   func(t *testing.T) (mergepipeline.RunResult, error)
	}{
		{"a conflict the rules could not settle", mergeFailureWork, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := newMqfRepo(t, nil)
			m.onFeature(t, "shared.txt", "branch side\n")
			mqfCommit(t, m.dir, "shared.txt", "main side\n")
			mqfGit(t, m.dir, "push", "-q", "origin", "main")
			return mqfRun(ctx, m.runner(t))
		}},
		{"a check that failed on the refreshed result", mergeFailureWork, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := newMqfRepo(t, nil)
			return mqfRun(ctx, m.runner(t, mqfRefresh, mqfMerge, mqfCheck("test ! -f feature.txt"), mqfPush))
		}},
		{"a failed check that the release gate turned into a held push", mergeFailureWork, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := newMqfRepo(t, nil)
			check := mqfCheck("exit 1")
			check.OnFailure = mergepipeline.OnFailureContinue
			r := m.runner(t, mqfRefresh, mqfMerge, check, mqfPush)
			r.ReleaseSize, r.ReleaseApproval = "patch", "auto"
			return mqfRun(ctx, r)
		}},
		{"the version check refused its commits", mergeFailureWork, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := mqfVersionRepo(t)
			m.onFeature(t, "cmd/datawatch/main.go", "package x\n\nvar Version = \"9.9.9\"\n")
			m.onFeature(t, "internal/server/api.go", "package x\n\nvar Version = \"9.9.9\"\n")
			return mqfRun(ctx, m.runner(t, mqfRefresh, mqfVersionCheck, mqfMerge, mqfPush))
		}},
		{"the author check refused its commits", mergeFailureWork, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := newMqfRepo(t, map[string]string{
				"Makefile": "check-outgoing:\n\t@! grep -q intruder \"$$OUTGOING_MANIFEST_DIR\"/identities.tsv\n",
			})
			m.onFeature(t, "more.txt", "more\n", "--author=intruder <intruder@example.invalid>")
			return mqfRun(ctx, m.runner(t))
		}},
		{"the secret check refused its commits", mergeFailureWork, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := newMqfRepo(t, nil)
			m.onFeature(t, "settings.txt", "aws_access_key_id = AKIA"+"Z7QRT4MNB2WXC8VD\n")
			return mqfRun(ctx, m.runner(t))
		}},
		{"remote not reachable", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := newMqfRepo(t, nil)
			mqfGit(t, m.dir, "remote", "set-url", "origin", filepath.Join(m.notes, "gone.git"))
			return mqfRun(ctx, m.runner(t))
		}},
		{"push not confirmed", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			r := newMqfRepo(t, nil).runner(t)
			r.Ship = silentPush{}
			return mqfRun(ctx, r)
		}},
		{"lock held", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			r := newMqfRepo(t, nil).runner(t)
			r.Locks = heldLock{}
			return mqfRun(ctx, r)
		}},
		{"checkout not clean", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := newMqfRepo(t, nil)
			if err := os.WriteFile(filepath.Join(m.dir, "left.txt"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			return mqfRun(ctx, m.runner(t))
		}},
		{"checkout not on main", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := newMqfRepo(t, nil)
			mqfGit(t, m.dir, "checkout", "-q", "feature")
			return mqfRun(ctx, m.runner(t))
		}},
		{"no pipeline could be chosen", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := newMqfRepo(t, map[string]string{mergepipeline.DefaultFileName: "steps: [nonsense\n"})
			r := m.runner(t)
			r.Resolver = &mergepipeline.Resolver{
				ProjectDir: func(string) (string, bool) { return m.dir, true },
				Settings: func(string) mergepipeline.Settings {
					return mergepipeline.Settings{FallbackOnBadFile: mergepipeline.FallbackNone}
				},
			}
			return mqfRun(ctx, r)
		}},
		{"pause", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			r := newMqfRepo(t, nil).runner(t)
			r.StillAllowed = func(context.Context) error { return errors.New("merging is paused by the operator") }
			return mqfRun(ctx, r)
		}},
		{"merge switch off", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			r := newMqfRepo(t, nil).runner(t)
			withMergeSwitch(func() bool { return false })(r)
			return mqfRun(ctx, r)
		}},
		{"timeout", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			slow := mqfCheck("sleep 20")
			slow.Timeout = 500 * time.Millisecond
			return mqfRun(ctx, newMqfRepo(t, nil).runner(t, mqfRefresh, mqfMerge, slow, mqfPush))
		}},
		{"daemon restart", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := newMqfRepo(t, nil)
			started := filepath.Join(m.notes, "started")
			r := m.runner(t, mqfRefresh, mqfMerge, mqfCheck("touch "+started+"; sleep 20"), mqfPush)
			stop, cancel := context.WithCancel(ctx)
			defer cancel()
			go func() {
				for stop.Err() == nil {
					if _, err := os.Stat(started); err == nil {
						cancel()
					}
					time.Sleep(10 * time.Millisecond)
				}
			}()
			return mqfRun(stop, r)
		}},
		{"branch moved since selection", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			r := newMqfRepo(t, nil).runner(t)
			r.Selection = mqfStaleSelection{}
			return mqfRun(ctx, r)
		}},
		{"a check that failed on main before the merge", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			return mqfRun(ctx, newMqfRepo(t, nil).runner(t, mqfRefresh, mqfCheck("exit 1"), mqfMerge, mqfPush))
		}},
		{"a check that failed on a moved main before the redo's merge", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := newMqfRepo(t, nil)
			r := m.runner(t, mqfRefresh, mqfCheck("test ! -f broken.txt"), mqfMerge, mqfPush)
			bare := mqfGit(t, m.dir, "remote", "get-url", "origin")
			other := filepath.Join(m.notes, "other")
			r.Ship = mqfMovingMain{once: &sync.Once{}, move: func() {
				mqfGit(t, m.dir, "clone", "-q", bare, other)
				mqfGit(t, other, "config", "user.email", "o@example.invalid")
				mqfGit(t, other, "config", "user.name", "Other")
				mqfCommit(t, other, "broken.txt", "someone else broke main\n")
				mqfGit(t, other, "push", "-q", "origin", "main")
			}}
			return mqfRun(ctx, r)
		}},
		{"a check whose command is missing", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			return mqfRun(ctx, newMqfRepo(t, nil).runner(t, mqfRefresh, mqfMerge, mqfCheck("no-such-check-tool"), mqfPush))
		}},
		{"a conflict with no way to ask the operator", mergeFailureWork, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := newMqfRepo(t, nil)
			m.onFeature(t, "shared.txt", "branch side\n")
			mqfCommit(t, m.dir, "shared.txt", "main side\n")
			mqfGit(t, m.dir, "push", "-q", "origin", "main")
			r := m.runner(t)
			r.Questions = nil
			return mqfRun(ctx, r)
		}},
		{"a release question with no way to ask it", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			r := newMqfRepo(t, nil).runner(t)
			r.ReleaseApproval, r.Questions = "ask", nil
			return mqfRun(ctx, r)
		}},
		{"version files that disagree at the branch tip", mergeFailureWork, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := mqfVersionRepo(t)
			m.onFeature(t, "internal/server/api.go", "package x\n\nvar Version = \"9.9.9\"\n")
			return mqfRun(ctx, m.runner(t, mqfRefresh, mqfVersionCheck, mqfMerge, mqfPush))
		}},
		{"a check whose make target needs a missing tool", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := newMqfRepo(t, map[string]string{"Makefile": "unit:\n\tno-such-check-tool\n"})
			return mqfRun(ctx, m.runner(t, mqfRefresh, mqfMerge, mqfCheck("make unit"), mqfPush))
		}},
		{"an outgoing check whose tool is missing", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			m := newMqfRepo(t, map[string]string{"Makefile": "check-outgoing:\n\tno-such-check-tool\n"})
			return mqfRun(ctx, m.runner(t))
		}},
		{"a failed command that is not a check", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			publish := mergepipeline.Step{Name: "publish", Kind: mergepipeline.KindShip, Command: "exit 1"}
			return mqfRun(ctx, newMqfRepo(t, nil).runner(t, mqfRefresh, mqfMerge, publish, mqfPush))
		}},
		{"a version check the project does not have", mergeFailureProject, func(t *testing.T) (mergepipeline.RunResult, error) {
			return mqfRun(ctx, newMqfRepo(t, nil).runner(t, mqfRefresh, mqfVersionCheck, mqfMerge, mqfPush))
		}},
	}
	for _, row := range rows {
		t.Run(row.cause, func(t *testing.T) {
			res, err := row.run(t)
			if res.Pushed || (err == nil && res.Run.Result == autonomous.MergeRunOK) {
				t.Fatalf("the run did not fail: err=%v steps=%+v", err, res.Run.Steps)
			}
			if got := classifyMergeRunFailure(res, err); got != row.want {
				t.Errorf("kind = %q, want %q; err=%v reason=%q steps=%+v", got, row.want, err, res.Run.Reason, res.Run.Steps)
			}
		})
	}
}

// Source: the landing queue design, "work is never sent back on a guess".
func TestUnknownFailureIsTheProjects(t *testing.T) {
	merged := autonomous.MergeStepRun{Step: "merge", Kind: "ship", Result: autonomous.MergeStepOK, Detail: "merged: feature"}
	failed := func(kind, detail string) []autonomous.MergeStepRun {
		return []autonomous.MergeStepRun{merged, {Step: "new step", Kind: kind, Result: autonomous.MergeStepFailed, Detail: detail}}
	}
	for name, c := range map[string]struct {
		res mergepipeline.RunResult
		err error
	}{
		"an error nobody has seen": {err: errors.New("something new broke")},
		"nothing at all":           {},
		"a failed step of an unlisted shape": {
			res: mergepipeline.RunResult{Run: autonomous.MergePipelineRun{Steps: failed("test", "something new broke")}},
			err: errors.New("step new step failed: something new broke"),
		},
		"a check killed by a signal": {
			res: mergepipeline.RunResult{Run: autonomous.MergePipelineRun{Steps: failed("test", "exit 137\n")}},
		},
		"work the remote already holds": {
			res: mergepipeline.RunResult{Pushed: true, Run: autonomous.MergePipelineRun{Steps: failed("test", "exit 1\n")}},
		},
	} {
		if got := classifyMergeRunFailure(c.res, c.err); got != mergeFailureProject {
			t.Errorf("%s: kind = %q, want %q", name, got, mergeFailureProject)
		}
	}
}
