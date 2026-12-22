package main

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	profilepkg "github.com/dmz006/datawatch/internal/profile"
)

// docs/datawatch-definitions.md, "PRD git worktree": a base that is not a branch name
// is refused; a reported one is not taken as the Automaton's branch.

func workerProject() *profilepkg.ProjectProfile {
	return &profilepkg.ProjectProfile{Git: profilepkg.GitSpec{
		Provider: "github", URL: "https://example.invalid/o/r", Branch: "main",
	}}
}

func workerManager(t *testing.T) *autonomouspkg.Manager {
	t.Helper()
	mgr, err := autonomouspkg.NewManager(t.TempDir(), autonomouspkg.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return mgr
}

func TestBranchInputWorkerBranchThatIsNotABranchNameIsNotTaken(t *testing.T) {
	for _, name := range []string{"-x", "--x", "a..b", "a b", "a\nb"} {
		var logged bytes.Buffer
		log.SetOutput(&logged)
		prd := &autonomouspkg.PRD{ID: "p1"}
		takeWorkerBranch(workerManager(t), prd, name, workerProject())
		log.SetOutput(os.Stderr)

		if g := prd.Git; g.Branch != "" || g.URL != "" || g.Provider != "" || g.BaseBranch != "" {
			t.Errorf("%q: git = %+v; want nothing taken", name, g)
		}
		quoted := strings.ReplaceAll(`"`+name+`"`, "\n", `\n`)
		if !strings.Contains(logged.String(), quoted) {
			t.Errorf("%q: log = %q; want the name quoted", name, logged.String())
		}
	}
}

func TestBranchInputWorkerBranchIsTakenWithItsRepository(t *testing.T) {
	prd := &autonomouspkg.PRD{ID: "p1"}
	takeWorkerBranch(workerManager(t), prd, "automaton/work", workerProject())
	g := prd.Git
	if g.Branch != "automaton/work" || g.URL != "https://example.invalid/o/r" || g.Provider != "github" || g.BaseBranch != "main" {
		t.Errorf("git = %+v", g)
	}
}

func TestBranchInputWorkerBranchKeepsWhatIsSet(t *testing.T) {
	prd := &autonomouspkg.PRD{ID: "p1"}
	prd.Git.BaseBranch = "release/10"
	takeWorkerBranch(workerManager(t), prd, "work", workerProject())
	if prd.Git.Branch != "work" || prd.Git.BaseBranch != "release/10" {
		t.Errorf("git = %+v; want the set base kept", prd.Git)
	}
	takeWorkerBranch(workerManager(t), prd, "other", workerProject())
	if prd.Git.Branch != "work" {
		t.Errorf("branch = %q; want the first one kept", prd.Git.Branch)
	}

	bare := &autonomouspkg.PRD{ID: "p2"}
	takeWorkerBranch(workerManager(t), bare, "work", nil)
	takeWorkerBranch(workerManager(t), bare, "", workerProject())
	if bare.Git.Branch != "work" || bare.Git.URL != "" {
		t.Errorf("git = %+v; want the branch alone", bare.Git)
	}
}
