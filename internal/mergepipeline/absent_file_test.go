package mergepipeline

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
)

const absentScript = "scripts/check-merge-version.sh"

func absentCommit(t *testing.T, dir string) {
	t.Helper()
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "shape the project")
}

func absentPutOrRemove(t *testing.T, dir, rel, body string) {
	t.Helper()
	if body == "" {
		runGit(t, dir, "rm", "-q", rel)
		return
	}
	putFile(t, dir, rel, body)
}

// absentRepo is the merge repository with no version script; an empty body removes the file.
func absentRepo(t *testing.T, changelog, readme string) string {
	t.Helper()
	dir := newMergeRepo(t)
	runGit(t, dir, "rm", "-q", absentScript)
	absentPutOrRemove(t, dir, "CHANGELOG.md", changelog)
	absentPutOrRemove(t, dir, "README.md", readme)
	absentCommit(t, dir)
	runGit(t, dir, "tag", "v1.2.3")
	withOrigin(t, dir)
	return dir
}

func absentRun(t *testing.T, r *Runner) (autonomous.MergePipelineRun, *fakeShip, error) {
	t.Helper()
	ship := &fakeShip{}
	r.VersionFiles, r.Project, r.Ship, r.Recorder = testVersionFiles, "p", ship, &memRecorder{}
	res, err := r.Run(context.Background(), RunRequest{Title: "release", Branches: []string{"feature"}})
	return res.Run, ship, err
}

func absentStep(t *testing.T, run autonomous.MergePipelineRun, name, result, detail string) {
	t.Helper()
	got := stepByName(t, run, name)
	if got.Result != result || !strings.Contains(got.Detail, detail) {
		t.Errorf("%s = %s %q, want %s with %q", name, got.Result, got.Detail, result, detail)
	}
}

var absentCases = []struct {
	name, changelog, readme, noChangelog, noReadme string
}{
	{
		name:        "files absent",
		noChangelog: "not run: the project has no CHANGELOG.md",
		noReadme:    "not run: the project has no README.md",
	},
	{
		name:        "lines absent",
		changelog:   "# Changelog\n\n## v1.2.3 — older\n",
		readme:      "# Project\n",
		noChangelog: `not run: CHANGELOG.md has no "## [Unreleased]" line`,
		noReadme:    "not run: README.md has no Current release: text",
	},
	{
		name:        "heading only mentioned in prose",
		changelog:   "# Changelog\n\nAdd entries under `## [Unreleased]`.\n",
		readme:      "# Project\n",
		noChangelog: `not run: CHANGELOG.md has no "## [Unreleased]" line`,
		noReadme:    "not run: README.md has no Current release: text",
	},
}

// docs/howto/merge-pipeline.md "Files a project does not keep": the built-in pipeline records the release steps not run for a file or line the project lacks and still merges.
func TestAbsentFileBuiltinPipelineMergesAndSaysNotRun(t *testing.T) {
	for _, c := range absentCases {
		t.Run(c.name, func(t *testing.T) {
			dir := absentRepo(t, c.changelog, c.readme)
			run, ship, err := absentRun(t, &Runner{Dir: dir})
			if err != nil || run.Result != autonomous.MergeRunOK {
				t.Fatalf("run = %q, %v: %+v", run.Result, err, run.Steps)
			}
			absentStep(t, run, "check-branch-versions", autonomous.MergeStepSkipped, "not run: the project has no "+absentScript)
			absentStep(t, run, "insert-changelog-heading", autonomous.MergeStepSkipped, c.noChangelog)
			absentStep(t, run, "set-readme-release-line", autonomous.MergeStepSkipped, c.noReadme)
			absentStep(t, run, "validate-release-bump", autonomous.MergeStepOK, "")
			if run.Validator == nil || !run.Validator.Pass {
				t.Fatalf("validator = %+v", run.Validator)
			}
			details := map[string]string{}
			for _, check := range run.Validator.Checks {
				details[check.Name] = check.Detail
			}
			if details[checkChangelogHeading] != c.noChangelog || details[checkReadmeLine] != c.noReadme {
				t.Errorf("validator details = %q", details)
			}
			files := strings.Fields(runGit(t, dir, "show", "--name-only", "--format=", "HEAD"))
			if !slices.Equal(files, testVersionFiles) {
				t.Errorf("release commit files = %q, want only the version files", files)
			}
			if !containsCall(ship.calls, "push main v1.2.4") {
				t.Errorf("ship calls = %q", ship.calls)
			}
		})
	}
}

// docs/howto/merge-pipeline.md "Files a project does not keep": a local file git ignores is not in the commit the run builds on.
func TestAbsentFileIgnoredLocalFileIsNotTheProjects(t *testing.T) {
	dir := absentRepo(t, "", "")
	putFile(t, dir, ".gitignore", "CHANGELOG.md\nREADME.md\n")
	absentCommit(t, dir)
	const changelog, readme = "## [Unreleased]\n", "Current release: v1.2.3 (2026-01-01)\n"
	putFile(t, dir, "CHANGELOG.md", changelog)
	putFile(t, dir, "README.md", readme)
	run, _, err := absentRun(t, &Runner{Dir: dir})
	if err != nil {
		t.Fatalf("run: %v: %+v", err, run.Steps)
	}
	absentStep(t, run, "insert-changelog-heading", autonomous.MergeStepSkipped, "not run: the project has no CHANGELOG.md")
	absentStep(t, run, "set-readme-release-line", autonomous.MergeStepSkipped, "not run: the project has no README.md")
	if readRepoText(t, dir, "CHANGELOG.md") != changelog || readRepoText(t, dir, "README.md") != readme {
		t.Error("a local file the project does not keep was rewritten")
	}
}

// docs/howto/merge-pipeline.md "Files a project does not keep": an isolated run records the release steps not run for every absent file.
func TestAbsentFileIsolatedRunSaysNotRun(t *testing.T) {
	dir := absentRepo(t, "", "")
	run, _, err := absentRun(t, &Runner{Dir: dir, Isolate: true, ScratchRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("run: %v: %+v", err, run.Steps)
	}
	for _, name := range []string{"check-branch-versions", "insert-changelog-heading", "set-readme-release-line"} {
		absentStep(t, run, name, autonomous.MergeStepSkipped, "not run: the project has no ")
	}
	absentStep(t, run, "validate-release-bump", autonomous.MergeStepOK, "")
}

func absentSteps(actions ...string) Definition {
	var steps []Step
	for _, a := range actions {
		for _, s := range DefaultDefinition().Steps {
			if s.Action == a {
				steps = append(steps, s)
			}
		}
	}
	return Definition{Steps: steps}
}

// docs/howto/merge-pipeline.md "Files a project does not keep": a project pipeline still runs its steps and fails on the absent file.
func TestAbsentFileProjectPipelineStillFails(t *testing.T) {
	cases := []struct {
		name, fails, detail string
		def                 Definition
	}{
		{"version check", "check-branch-versions", "version check failed", absentSteps(ActionCheckBranchVersions)},
		{"changelog", "insert-changelog-heading", "CHANGELOG.md", absentSteps(ActionSetReleaseVersion, ActionInsertChangelog)},
		{"readme", "set-readme-release-line", "README.md", absentSteps(ActionSetReleaseVersion, ActionSetReadmeReleaseLine)},
		{"commit", "commit-release-bump", "CHANGELOG.md", absentSteps(ActionSetReleaseVersion, ActionCommitReleaseBump)},
		{"validator changelog", "validate-release-bump", checkChangelogHeading + ": could not read", absentSteps(ActionSetReleaseVersion, ActionValidateReleaseBump)},
		{"validator readme", "validate-release-bump", checkReadmeLine + ": could not read", absentSteps(ActionSetReleaseVersion, ActionValidateReleaseBump)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := absentRepo(t, "", "")
			run, _, err := absentRun(t, &Runner{Dir: dir, Resolver: resolverWithRecord(t, c.def)})
			if err == nil {
				t.Fatalf("run did not fail: %+v", run.Steps)
			}
			absentStep(t, run, c.fails, autonomous.MergeStepFailed, c.detail)
		})
	}
}

// docs/howto/merge-pipeline.md "Files a project does not keep": a pipeline from a project file fails when its check script is absent.
func TestAbsentFileProjectFilePipelineStillFails(t *testing.T) {
	dir := absentRepo(t, "", "")
	putFile(t, dir, DefaultFileName, "steps:\n  - name: check-branch-versions\n    kind: custom\n    action: "+ActionCheckBranchVersions+"\n")
	absentCommit(t, dir)
	res := &Resolver{ProjectDir: func(string) (string, bool) { return dir, true }}
	run, _, err := absentRun(t, &Runner{Dir: dir, Resolver: res})
	if err == nil || run.Source != string(SourceFile) {
		t.Fatalf("run source %q, error %v: %+v", run.Source, err, run.Steps)
	}
	absentStep(t, run, "check-branch-versions", autonomous.MergeStepFailed, "version check failed")
}

// docs/howto/merge-pipeline.md "Files a project does not keep": a branch that drops a kept file or its entry fails the run.
func TestAbsentFileBaseThatKeepsItStillFails(t *testing.T) {
	const changelog, readme = "insert-changelog-heading", "set-readme-release-line"
	cases := []struct {
		name, rel, baseBody, branchBody, fails string
	}{
		{"branch deletes the changelog", "CHANGELOG.md", "", "", changelog},
		{"branch drops the unreleased line", "CHANGELOG.md", "", "# Changelog\n", changelog},
		{"branch deletes the readme", "README.md", "", "", readme},
		{"base line of another shape", "README.md", "# P\n\nCurrent release: v1.2.3\n", "-", readme},
		{"base text outside a release line", "README.md", "# P\n\nSee the Current release: page.\n", "-", readme},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := newMergeRepo(t)
			if c.baseBody != "" {
				putFile(t, dir, c.rel, c.baseBody)
				absentCommit(t, dir)
			}
			if c.branchBody != "-" {
				runGit(t, dir, "checkout", "-q", "feature")
				absentPutOrRemove(t, dir, c.rel, c.branchBody)
				absentCommit(t, dir)
				runGit(t, dir, "checkout", "-q", "main")
			}
			run, ship, err := absentRun(t, &Runner{Dir: dir})
			if err == nil || containsCall(ship.calls, "push main v1.2.4") {
				t.Fatalf("run error %v, ship calls %q", err, ship.calls)
			}
			absentStep(t, run, c.fails, autonomous.MergeStepFailed, "")
		})
	}
}

// docs/howto/merge-pipeline.md "Files a project does not keep": a file reached through a link is never read as absent.
func TestAbsentFileLinkedFileIsNotReadAsAbsent(t *testing.T) {
	dir := newMergeRepo(t)
	link := func(from, to string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(to)), 0o755); err != nil {
			t.Fatal(err)
		}
		runGit(t, dir, "mv", from, to)
		if err := os.Symlink(to, filepath.Join(dir, from)); err != nil {
			t.Skipf("no symlinks here: %v", err)
		}
	}
	link("scripts", "tools")
	link("README.md", "docs/README.md")
	absentCommit(t, dir)
	run, _, _ := absentRun(t, &Runner{Dir: dir})
	absentStep(t, run, "check-branch-versions", autonomous.MergeStepOK, "passed the version check")
	absentStep(t, run, "set-readme-release-line", autonomous.MergeStepOK, "to v1.2.4")
}

// docs/howto/merge-pipeline.md "Files a project does not keep": this repository keeps every file, so the built-in pipeline still runs every release step.
func TestAbsentFileThisRepositoryRunsEveryStep(t *testing.T) {
	dir := newMergeRepo(t)
	for _, rel := range []string{"CHANGELOG.md", "README.md", absentScript} {
		data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		putFile(t, dir, rel, string(data))
	}
	absentCommit(t, dir)
	runGit(t, dir, "tag", "v1.2.3")
	withOrigin(t, dir)
	run, _, err := absentRun(t, &Runner{Dir: dir})
	if err != nil {
		t.Fatalf("run: %v: %+v", err, run.Steps)
	}
	for _, name := range []string{"check-branch-versions", "insert-changelog-heading", "set-readme-release-line", "validate-release-bump"} {
		absentStep(t, run, name, autonomous.MergeStepOK, "")
	}
	files := strings.Fields(runGit(t, dir, "show", "--name-only", "--format=", "HEAD"))
	for _, rel := range []string{"CHANGELOG.md", "README.md"} {
		if !slices.Contains(files, rel) {
			t.Errorf("release commit files = %q, want %s", files, rel)
		}
	}
}
