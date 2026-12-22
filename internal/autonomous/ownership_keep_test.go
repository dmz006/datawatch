package autonomous

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/ownership"
)

type keepRig struct {
	repo, wtDir string
	l           *ownership.Ledger
	m           *Manager
	store       *QuestionStore
}

func newKeepRig(t *testing.T, channel bool) *keepRig {
	t.Helper()
	repo, _ := fixtureRepo(t)
	l, _ := testOwnershipLedger(t, nil)
	m, wtDir := ownedManager(t, repo, config.CleanupModeOn)
	r := &keepRig{repo: repo, wtDir: wtDir, l: l, m: m}
	if channel {
		store, err := NewQuestionStore(filepath.Join(t.TempDir(), "questions.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		api := NewAPI(m)
		store.SetChangeHook(func(c QuestionChange) { api.OnQuestionChange(c) })
		m.SetDecisionGate(store, func() config.AutonomousQuestionsConfig {
			return config.AutonomousQuestionsConfig{Enabled: true}
		})
		r.store = store
	}
	return r
}

func (r *keepRig) automaton(t *testing.T, id string, status PRDStatus, mk func(*testing.T, *keepRig, *PRD)) *PRD {
	t.Helper()
	prd, _ := ownedAutomaton(t, r.m, r.repo, r.wtDir, id, status)
	mk(t, r, prd)
	return prd
}

func (r *keepRig) questions(prd *PRD) []Question {
	return r.store.List(QuestionFilter{PRDID: prd.ID, Asker: finishedWorkAsker})
}

type keepCase struct {
	name   string
	reason string
	inside string
	mk     func(*testing.T, *keepRig, *PRD)
}

var keepCases = []keepCase{
	{"unlanded commit", "held", "1 commit(s)", func(t *testing.T, r *keepRig, p *PRD) {
		gitCmd(t, p.ProjectDir, "commit", "--allow-empty", "-m", "not landed")
	}},
	{"uncommitted file", "dirty", "work.txt", func(t *testing.T, r *keepRig, p *PRD) {
		keepWrite(t, p.ProjectDir, "work.txt", "unsaved\n")
	}},
	{"ignored-path file", "dirty", ".datawatch/reports/audit.md", func(t *testing.T, r *keepRig, p *PRD) {
		ignoreDatawatch(t, r.repo)
		keepWrite(t, p.ProjectDir, ".datawatch/reports/audit.md", "the only copy\n")
	}},
}

func (r *keepRig) endPass(prd *PRD) {
	r.m.ReleaseAutomatonWorktree(prd)
	r.m.ReleaseAutomatonWorktree(prd)
	r.m.CleanupWorktreesPass()
}

func mustBeKept(t *testing.T, l *ownership.Ledger, id, reason string) {
	t.Helper()
	for _, kind := range []ownership.Kind{ownership.KindWorktree, ownership.KindBranch} {
		r := ownedRow(t, l, ownership.LevelAutomaton, id, kind)
		if r.State != ownership.StateKeep || !strings.Contains(r.Evidence.Reason, reason) {
			t.Fatalf("%s row = %+v, want work to keep with %q", kind, r, reason)
		}
	}
}

func mustStillBeThere(t *testing.T, repo string, prd *PRD) {
	t.Helper()
	if !branchExists(t, repo, prd.Git.Branch) {
		t.Fatalf("branch %s was removed", prd.Git.Branch)
	}
	if _, err := os.Stat(prd.ProjectDir); err != nil {
		t.Fatalf("work tree was removed: %v", err)
	}
}

// Source: docs/datawatch-definitions.md, "Automaton detail": when a cancelled Automaton's work is kept, one question asks what should happen to it; answering it does not remove the work either
func TestCancelledWorkWithUnlandedCommitsIsKeptAndAskedOnce(t *testing.T) {
	for _, c := range keepCases {
		t.Run(c.name, func(t *testing.T) {
			r := newKeepRig(t, true)
			prd := r.automaton(t, "kept", PRDCancelled, c.mk)
			r.endPass(prd)
			mustBeKept(t, r.l, prd.ID, c.reason)
			mustStillBeThere(t, r.repo, prd)
			qs := r.questions(prd)
			if len(qs) != 1 || qs[0].State != QuestionOpen || len(qs[0].Options) != 3 {
				t.Fatalf("questions after three passes = %+v, want one open question with the three options", qs)
			}
			for _, want := range []string{"Nothing is removed yet", prd.Git.Branch, c.inside} {
				if !strings.Contains(qs[0].Text, want) {
					t.Fatalf("question text lacks %q: %s", want, qs[0].Text)
				}
			}
			if !strings.HasPrefix(qs[0].Text, "Nothing is removed yet") {
				t.Fatalf("the first sentence must say nothing is removed: %s", qs[0].Text)
			}
			again := FinishedWorkFinding{Automaton: prd.ID, Title: prd.Title, Status: string(PRDCancelled), Cause: FinishedWorkNotMerged, Branch: prd.Git.Branch, Ahead: 1}
			if _, isNew := r.m.raiseFinishedWorkQuestion(prd, again, fwCandidate{id: prd.ID, cause: again.Cause}); isNew || len(r.questions(prd)) != 1 {
				t.Fatalf("the finished-work sweep would raise a second question: new=%v questions=%d", isNew, len(r.questions(prd)))
			}
		})
	}

	t.Run("an answer leaves the row and the work", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "answered", PRDCancelled, keepCases[1].mk)
		r.endPass(prd)
		qs := r.questions(prd)
		if len(qs) != 1 {
			t.Fatalf("questions before the answer = %d, want 1", len(qs))
		}
		q := qs[0]
		if _, err := r.store.Answer(q.ID, Answer{Actor: "dave", Surface: "test", ChosenOptionID: FinishedWorkOptionLeave, Quote: "leave it"}); err != nil {
			t.Fatal(err)
		}
		r.endPass(prd)
		mustBeKept(t, r.l, prd.ID, "dirty")
		mustStillBeThere(t, r.repo, prd)
		if n := len(r.questions(prd)); n != 1 {
			t.Fatalf("questions after the answer and another pass = %d, want 1", n)
		}
	})

	t.Run("a removed row beside a kept one asks nothing more", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "half", PRDCancelled, keepCases[0].mk)
		r.endPass(prd)
		qs := r.questions(prd)
		if len(qs) != 1 {
			t.Fatalf("questions before the answer = %d, want 1", len(qs))
		}
		if _, err := r.store.Answer(qs[0].ID, Answer{Actor: "dave", Surface: "test", ChosenOptionID: FinishedWorkOptionLeave, Quote: "leave it"}); err != nil {
			t.Fatal(err)
		}
		gitCmd(t, r.repo, "worktree", "remove", "--force", prd.ProjectDir)
		r.endPass(prd)
		if row := ownedRow(t, r.l, ownership.LevelAutomaton, prd.ID, ownership.KindWorktree); row.State != ownership.StateRemoved {
			t.Fatalf("fixture: worktree row = %+v, want removed", row)
		}
		if n := len(r.questions(prd)); n != 1 {
			t.Fatalf("questions after a row was removed = %d, want 1", n)
		}
	})

	t.Run("the question channel off still keeps the work", func(t *testing.T) {
		r := newKeepRig(t, false)
		prd := r.automaton(t, "quiet", PRDCancelled, keepCases[0].mk)
		r.endPass(prd)
		mustBeKept(t, r.l, prd.ID, "held")
		mustStillBeThere(t, r.repo, prd)
	})

	t.Run("the question channel disabled raises nothing", func(t *testing.T) {
		r := newKeepRig(t, true)
		r.m.SetDecisionGate(r.store, func() config.AutonomousQuestionsConfig { return config.AutonomousQuestionsConfig{Enabled: false} })
		prd := r.automaton(t, "off", PRDCancelled, keepCases[1].mk)
		r.endPass(prd)
		mustBeKept(t, r.l, prd.ID, "dirty")
		if n := len(r.questions(prd)); n != 0 {
			t.Fatalf("questions with the channel off = %d, want 0", n)
		}
	})

	t.Run("completed work is left to the finished-work sweep", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "done", PRDCompleted, keepCases[0].mk)
		r.endPass(prd)
		mustBeKept(t, r.l, prd.ID, "held")
		if n := len(r.questions(prd)); n != 0 {
			t.Fatalf("questions for a completed Automaton = %d, want 0 from the cancel path", n)
		}
	})

	t.Run("clean cancelled work raises nothing", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "clean", PRDCancelled, func(*testing.T, *keepRig, *PRD) {})
		r.endPass(prd)
		if n := len(r.questions(prd)); n != 0 {
			t.Fatalf("questions for clean work = %d, want 0", n)
		}
		if branchExists(t, r.repo, prd.Git.Branch) {
			t.Fatal("fixture: clean work was not released")
		}
	})
}

// Source: docs/datawatch-definitions.md, "Automaton detail": a permanent delete is refused while the Automaton's work, or a spawned Automaton's, is not on the default branch and is kept; an Automaton that never made a work area is not refused
func TestDeleteRefusedWhileWorkIsUnlanded(t *testing.T) {
	for _, c := range keepCases {
		t.Run(c.name, func(t *testing.T) {
			r := newKeepRig(t, true)
			prd := r.automaton(t, "held", PRDCancelled, c.mk)
			r.endPass(prd)
			err := r.m.DeletePRD(prd.ID)
			if err == nil {
				t.Fatal("delete was not refused")
			}
			for _, want := range []string{prd.ID, prd.Git.Branch, c.reason} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("refusal lacks %q: %v", want, err)
				}
			}
			if _, ok := r.m.Store().GetPRD(prd.ID); !ok {
				t.Fatal("the Automaton record was deleted")
			}
			if err := NewAPI(r.m).DeletePRD(prd.ID); err == nil {
				t.Fatal("the API delete was not refused")
			}
			mustStillBeThere(t, r.repo, prd)
			mustBeKept(t, r.l, prd.ID, c.reason)
		})
	}

	t.Run("an Automaton that never ran is deleted", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := &PRD{ID: "never", Title: "never ran", Status: PRDCancelled}
		if err := r.m.Store().SavePRD(prd); err != nil {
			t.Fatal(err)
		}
		if err := r.m.DeletePRD(prd.ID); err != nil {
			t.Fatalf("delete of never-run work: %v", err)
		}
	})

	t.Run("released work is deleted", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "released", PRDCancelled, func(*testing.T, *keepRig, *PRD) {})
		r.endPass(prd)
		if err := r.m.DeletePRD(prd.ID); err != nil {
			t.Fatalf("delete of released work: %v", err)
		}
	})

	t.Run("kept work that is gone is deleted", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "vanished", PRDCancelled, keepCases[1].mk)
		r.endPass(prd)
		gitCmd(t, r.repo, "worktree", "remove", "--force", prd.ProjectDir)
		gitCmd(t, r.repo, "branch", "-D", prd.Git.Branch)
		if err := r.m.DeletePRD(prd.ID); err != nil {
			t.Fatalf("delete after the work was removed by hand: %v", err)
		}
	})

	t.Run("work kept by a spawned Automaton refuses its parent", func(t *testing.T) {
		r := newKeepRig(t, true)
		parent := &PRD{ID: "parent", Title: "parent", Status: PRDCancelled}
		if err := r.m.Store().SavePRD(parent); err != nil {
			t.Fatal(err)
		}
		child := r.automaton(t, "child", PRDCancelled, keepCases[1].mk)
		child.ParentPRDID = parent.ID
		if err := r.m.Store().SavePRD(child); err != nil {
			t.Fatal(err)
		}
		r.endPass(child)
		err := r.m.DeletePRD(parent.ID)
		if err == nil || !strings.Contains(err.Error(), child.ID) || !strings.Contains(err.Error(), child.Git.Branch) {
			t.Fatalf("parent delete = %v, want a refusal naming %s and %s", err, child.ID, child.Git.Branch)
		}
	})

	// Source: docs/howto/automaton-worktree-cleanup.md, "Deleting an Automaton": a permanent delete is also refused when no clean-up pass has judged the work yet and the work is not on the default branch; nothing is removed by the refusal
	t.Run("unlanded work no pass has judged yet is refused", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "unjudged", PRDCancelled, keepCases[0].mk)
		err := r.m.DeletePRD(prd.ID)
		if err == nil {
			t.Fatal("delete was not refused")
		}
		for _, want := range []string{prd.ID, prd.Git.Branch, "nothing has been removed"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("refusal lacks %q: %v", want, err)
			}
		}
		if _, ok := r.m.Store().GetPRD(prd.ID); !ok {
			t.Fatal("the Automaton record was deleted")
		}
		mustStillBeThere(t, r.repo, prd)
		if row := ownedRow(t, r.l, ownership.LevelAutomaton, prd.ID, ownership.KindBranch); row.State == ownership.StateKeep {
			t.Fatalf("the refusal changed the branch row: %+v", row)
		}
		if n := len(r.questions(prd)); n != 0 {
			t.Fatalf("questions after the refused delete = %d, want 0", n)
		}
	})

	t.Run("unlanded work is refused with cleanup_mode off", func(t *testing.T) {
		r := newKeepRig(t, true)
		r.m.mu.Lock()
		r.m.cfg.Automation.CleanupMode = config.CleanupModeOff
		r.m.mu.Unlock()
		prd := r.automaton(t, "modeoff", PRDCancelled, keepCases[0].mk)
		r.endPass(prd)
		err := r.m.DeletePRD(prd.ID)
		if err == nil || !strings.Contains(err.Error(), prd.Git.Branch) {
			t.Fatalf("delete with cleanup_mode off = %v, want a refusal naming %s", err, prd.Git.Branch)
		}
		mustStillBeThere(t, r.repo, prd)
	})

	// Source: docs/howto/automaton-worktree-cleanup.md, "Deleting an Automaton": the delete is refused the same way when the branch holds commits that are not on the default branch, whatever cleanup_mode says
	t.Run("an unlanded branch with a missing recorded base is refused", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "nobasefound", PRDCancelled, keepCases[0].mk)
		prd.Git.BaseBranch = "no-such-base"
		if err := r.m.Store().SavePRD(prd); err != nil {
			t.Fatal(err)
		}
		err := r.m.DeletePRD(prd.ID)
		if err == nil {
			t.Fatal("delete was not refused")
		}
		for _, want := range []string{prd.ID, prd.Git.Branch, "nothing has been removed"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("refusal lacks %q: %v", want, err)
			}
		}
		if _, ok := r.m.Store().GetPRD(prd.ID); !ok {
			t.Fatal("the Automaton record was deleted")
		}
		mustStillBeThere(t, r.repo, prd)
	})

	t.Run("landed work no pass has judged yet is deleted", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "landed", PRDCancelled, func(t *testing.T, r *keepRig, p *PRD) {
			gitCmd(t, p.ProjectDir, "commit", "--allow-empty", "-m", "landed")
			gitCmd(t, r.repo, "merge", "--ff-only", p.Git.Branch)
		})
		if err := r.m.DeletePRD(prd.ID); err != nil {
			t.Fatalf("delete of landed work: %v", err)
		}
	})

	t.Run("landed work with other commit ids no pass has judged yet is deleted", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "picked", PRDCancelled, func(t *testing.T, r *keepRig, p *PRD) {
			keepWrite(t, p.ProjectDir, "picked.txt", "work\n")
			gitCmd(t, p.ProjectDir, "add", "picked.txt")
			gitCmd(t, p.ProjectDir, "commit", "-m", "picked work")
			gitCmd(t, r.repo, "commit", "--allow-empty", "-m", "trunk moved on")
			gitCmd(t, r.repo, "cherry-pick", p.Git.Branch)
		})
		if err := r.m.DeletePRD(prd.ID); err != nil {
			t.Fatalf("delete of work landed by cherry-pick: %v", err)
		}
	})

	t.Run("an Automaton with no base branch recorded is not judged", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "nobase", PRDCancelled, keepCases[0].mk)
		prd.Git.BaseBranch = ""
		if err := r.m.Store().SavePRD(prd); err != nil {
			t.Fatal(err)
		}
		if err := r.m.DeletePRD(prd.ID); err != nil {
			t.Fatalf("delete with no base branch to compare with: %v", err)
		}
	})

	t.Run("only the Automaton's own branch is judged", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "taskwork", PRDCancelled, func(t *testing.T, r *keepRig, p *PRD) {
			gitCmd(t, p.Story[0].Tasks[0].WorktreePath, "commit", "--allow-empty", "-m", "task commit")
		})
		if err := r.m.DeletePRD(prd.ID); err != nil {
			t.Fatalf("delete with only a task branch ahead: %v", err)
		}
	})

	t.Run("unjudged work whose branch was removed by hand is deleted", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "byhand", PRDCancelled, keepCases[0].mk)
		gitCmd(t, r.repo, "worktree", "remove", "--force", prd.ProjectDir)
		gitCmd(t, r.repo, "branch", "-D", prd.Git.Branch)
		if err := r.m.DeletePRD(prd.ID); err != nil {
			t.Fatalf("delete after the branch was removed by hand: %v", err)
		}
	})

	t.Run("unjudged unlanded work of a completed Automaton is left to the finished-work sweep", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "finished", PRDCompleted, keepCases[0].mk)
		if err := r.m.DeletePRD(prd.ID); err != nil {
			t.Fatalf("delete of completed work: %v", err)
		}
	})

	t.Run("unlanded work of a spawned Automaton no pass has judged refuses its parent", func(t *testing.T) {
		r := newKeepRig(t, true)
		parent := &PRD{ID: "parent2", Title: "parent", Status: PRDCancelled}
		if err := r.m.Store().SavePRD(parent); err != nil {
			t.Fatal(err)
		}
		child := r.automaton(t, "child2", PRDCancelled, keepCases[0].mk)
		child.ParentPRDID = parent.ID
		if err := r.m.Store().SavePRD(child); err != nil {
			t.Fatal(err)
		}
		err := r.m.DeletePRD(parent.ID)
		if err == nil || !strings.Contains(err.Error(), child.ID) || !strings.Contains(err.Error(), child.Git.Branch) {
			t.Fatalf("parent delete = %v, want a refusal naming %s and %s", err, child.ID, child.Git.Branch)
		}
	})

	t.Run("completed work that is kept is refused too", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "completed", PRDCompleted, keepCases[0].mk)
		r.endPass(prd)
		if err := r.m.DeletePRD(prd.ID); err == nil {
			t.Fatal("delete was not refused")
		}
	})
}

// Source: docs/datawatch-definitions.md, "Automaton detail": the refusal names the branch and what is in it
func TestKeptWorkIsNamedFromWhatIsGiven(t *testing.T) {
	repo, _ := fixtureRepo(t)
	dirty := filepath.Join(t.TempDir(), "dirty")
	gitCmd(t, repo, "worktree", "add", "-q", "-b", "named", dirty, "trunk")
	for _, f := range []string{"a.txt", "b.txt", "c.txt", "d.txt", "e.txt", "f.txt", "g.txt"} {
		keepWrite(t, dirty, f, "unsaved\n")
	}
	ctx := context.Background()
	prd := &PRD{ID: "named", Title: "named", Git: GitWorkflow{BaseBranch: "trunk"}}

	t.Run("seven files are listed as five and a count", func(t *testing.T) {
		got := keptWorkContents(ctx, repo, prd, WorktreeCleanupSkipped{Branch: "named", Worktree: dirty, Reason: "dirty"})
		if !strings.Contains(got, "a.txt, b.txt, c.txt, d.txt, e.txt and 2 more") || strings.Contains(got, "f.txt") {
			t.Fatalf("contents = %q", got)
		}
	})
	t.Run("files the guard named are not mixed with the work tree status", func(t *testing.T) {
		got := keptWorkContents(ctx, repo, prd, WorktreeCleanupSkipped{Branch: "named", Worktree: dirty, Reason: "dirty", Files: []string{"x.txt"}})
		if !strings.Contains(got, "x.txt") || strings.Contains(got, "a.txt") {
			t.Fatalf("contents = %q", got)
		}
	})
	t.Run("the detail is kept", func(t *testing.T) {
		got := keptWorkContents(ctx, repo, prd, WorktreeCleanupSkipped{Branch: "named", Reason: "dirty", Detail: "the work tree holds real files in an ignored folder"})
		if !strings.Contains(got, "the work tree holds real files in an ignored folder") {
			t.Fatalf("contents = %q", got)
		}
	})
	t.Run("nothing but the reason is left to name", func(t *testing.T) {
		noise := t.TempDir()
		gitCmd(t, noise, "init", "-q")
		keepWrite(t, noise, "noise.txt", "in the current folder\n")
		t.Chdir(noise)
		if got := keptWorkContents(ctx, repo, &PRD{ID: "bare"}, WorktreeCleanupSkipped{Reason: "held"}); got != "held" {
			t.Fatalf("contents = %q, want the reason alone", got)
		}
	})
	t.Run("no base branch names no commit count", func(t *testing.T) {
		gitCmd(t, dirty, "add", ".")
		gitCmd(t, dirty, "commit", "-q", "-m", "ahead")
		got := keptWorkContents(ctx, repo, &PRD{ID: "nobase"}, WorktreeCleanupSkipped{Branch: "named", Reason: "held"})
		if got != "held" {
			t.Fatalf("contents = %q, want the reason alone", got)
		}
	})
	t.Run("a missing ledger keeps nothing", func(t *testing.T) {
		prev := ownership.Default()
		ownership.SetDefault(nil)
		t.Cleanup(func() { ownership.SetDefault(prev) })
		if got := keptWork(ctx, "named"); got != "" {
			t.Fatalf("keptWork = %q, want none", got)
		}
	})
}

// Source: docs/datawatch-definitions.md, "Automaton detail": answering the question does not remove the work either
func TestCancelledWorkStaysKeptWhenTheQuestionCannotBeSaved(t *testing.T) {
	r := newKeepRig(t, true)
	prd := r.automaton(t, "unsaved", PRDCancelled, keepCases[1].mk)
	dir := filepath.Dir(r.store.path)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.endPass(prd)
	mustBeKept(t, r.l, prd.ID, "dirty")
	mustStillBeThere(t, r.repo, prd)
}
