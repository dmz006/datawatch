package mergepipeline

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
)

// Source: the landing queue design, "a landing run is refresh, the project's checks, merge, push, record the landing".
func TestQueueRunSkipsReleaseAndDeploySteps(t *testing.T) {
	land := func(t *testing.T, r *Runner) RunResult {
		t.Helper()
		r.Landing = &queueLandings{}
		res, err := r.Run(t.Context(), RunRequest{Title: "Add the feature", Branches: []string{"feature"}, AutomatonID: "a1"})
		if err != nil || !res.Pushed {
			t.Fatalf("landing: err=%v pushed=%v steps=%+v", err, res.Pushed, res.Run.Steps)
		}
		return res
	}

	t.Run("a queue landing has no release, deploy or post-ship step", func(t *testing.T) {
		s := newSandbox(t)
		def := DefaultDefinition()
		def.Steps = append(def.Steps,
			Step{Name: "own tag", Kind: KindTag, Command: "touch " + s.note("tag")},
			Step{Name: "own bump", Kind: KindVersionBump, Command: "touch " + s.note("bump")},
			Step{Name: "own deploy", Kind: KindDeploy, Command: "touch " + s.note("deploy")})
		def.Steps = append(def.Steps[:4:4], append([]Step{check("unit tests", "test -f feature.txt && touch "+s.note("checked"))}, def.Steps[4:]...)...)
		r := s.runner(t, def)
		notify := &fakeNotify{}
		r.Notifier = notify
		r.PostShip = PostShipSettings{Enabled: true, NotifyTemplate: "shipped",
			Hooks: []PostShipHook{{Name: "notify", Builtin: "notify", Enabled: true}}}

		res := land(t, r.ForQueueLanding(t.TempDir()))

		got := stepResults(res.Run)
		for _, name := range []string{"rebase-onto-main", "check-branch-versions", "unit tests", "merge-branches", "push-release", landingStepName} {
			if got[name] != autonomous.MergeStepOK {
				t.Errorf("step %s = %q, want ok", name, got[name])
			}
		}
		for _, name := range []string{"set-release-version", "insert-changelog-heading", "set-readme-release-line", "commit-release-bump", "tag-release", "validate-release-bump"} {
			if got[name] != autonomous.MergeStepSkipped {
				t.Errorf("release step %s = %q, want skipped", name, got[name])
			}
		}
		for _, name := range []string{"deploy-latest", "own deploy", "own tag", "own bump", "notify"} {
			if result, ran := got[name]; ran {
				t.Errorf("step %s is part of the landing (%s)", name, result)
			}
		}
		if s.read("tag")+s.read("bump")+s.read("deploy") != "" || res.Run.ReleaseVersion != "" {
			t.Errorf("a release was made: version %q", res.Run.ReleaseVersion)
		}
		if tags := runGit(t, s.bare, "tag", "--list"); tags != "" {
			t.Errorf("tags on the remote: %s", tags)
		}
		if v := runGit(t, s.bare, "show", "refs/heads/main:"+testVersionFiles[0]); !strings.Contains(v, `"1.2.3"`) {
			t.Errorf("the version moved: %s", v)
		}
		if files := runGit(t, s.bare, "ls-tree", "--name-only", "refs/heads/main"); !strings.Contains(files, "feature.txt") {
			t.Errorf("the work is not on the remote: %s", files)
		}
	})

	// The release gate is not wired here; the daemon wires it, so this does not show such a project lands there.
	t.Run("a repository with no version file and no README release line lands", func(t *testing.T) {
		dir := t.TempDir()
		runGit(t, dir, "init", "-q", "-b", "main")
		runGit(t, dir, "config", "user.email", "t@example.invalid")
		runGit(t, dir, "config", "user.name", "Test")
		runGit(t, dir, "config", "commit.gpgsign", "false")
		putFile(t, dir, "base.txt", "base\n")
		runGit(t, dir, "add", "-A")
		runGit(t, dir, "commit", "-q", "-m", "base")
		runGit(t, dir, "checkout", "-q", "-b", "feature")
		putFile(t, dir, "feature.txt", "new\n")
		runGit(t, dir, "add", "-A")
		runGit(t, dir, "commit", "-q", "-m", "feature work")
		runGit(t, dir, "checkout", "-q", "main")
		bare := withOrigin(t, dir)
		r := &Runner{Dir: dir, Project: "other", Ship: ExecShipRunner{}, Isolate: true, ScratchRoot: t.TempDir()}

		land(t, r.ForQueueLanding(t.TempDir()))

		if files := runGit(t, bare, "ls-tree", "--name-only", "refs/heads/main"); !strings.Contains(files, "feature.txt") {
			t.Errorf("the work is not on the remote: %s", files)
		}
	})

	t.Run("a queue landing keeps the Automaton's own release approval", func(t *testing.T) {
		s := newSandbox(t)
		r := s.runner(t, noTagSteps())
		r.ReleaseApproval = "auto"
		r.ReleaseFor = func(string) (ReleaseFacts, bool) { return ReleaseFacts{Size: "major", Approval: "manual"}, true }
		r.Landing = &queueLandings{}
		res, err := r.ForQueueLanding(t.TempDir()).Run(t.Context(), RunRequest{Title: "Add the feature", Branches: []string{"feature"}, AutomatonID: "a1"})
		if err != nil || res.Pushed {
			t.Errorf("pushed=%v err=%v: the manual approval was not kept", res.Pushed, err)
		}
	})

	t.Run("the base repository keeps its whole pipeline", func(t *testing.T) {
		s := newSandbox(t)
		res := land(t, s.runner(t, noTagSteps()).ForQueueLanding(s.dir+"/"))
		if res.Run.ReleaseVersion != "1.2.4" || stepResults(res.Run)["set-release-version"] != autonomous.MergeStepOK {
			t.Errorf("version %q steps %+v", res.Run.ReleaseVersion, res.Run.Steps)
		}
	})
}

type queueLandings struct{ commits []string }

func (q *queueLandings) RecordMergeLanding(_ context.Context, _, _, commit string, _ time.Time) (*autonomous.PRD, error) {
	q.commits = append(q.commits, commit)
	return &autonomous.PRD{}, nil
}
