package autonomous

import (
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

// Source: the ownership ledger design, move 2 ("Cancelled or abandoned work"): unlanded commits and uncommitted or ignored-path files make the row work to keep and raise one question; nothing is removed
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

// Source: the ownership ledger design, move 2 and checkpoint 11: delete refuses an Automaton whose work is kept, and never-run work is not refused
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

	t.Run("work no pass has judged yet is not refused", func(t *testing.T) {
		r := newKeepRig(t, true)
		prd := r.automaton(t, "unjudged", PRDCancelled, keepCases[1].mk)
		if err := r.m.DeletePRD(prd.ID); err != nil {
			t.Fatalf("delete before any clean-up pass: %v", err)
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
