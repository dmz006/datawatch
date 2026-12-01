package autonomous

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

const emptyDiffTestSummary = "verifier: no changes detected (diff empty and no new files); task produced no output"

// docsSetTestTasks returns a sibling and the docs set task. The docs set task
// does not depend on the sibling, so it runs even when the sibling is held.
func docsSetTestTasks(siblingStatus TaskStatus) []Task {
	return []Task{
		{ID: "sib-1", Title: "Implement it", Spec: "do it", Status: siblingStatus},
		{ID: "docs-1", Title: "Docs set " + TaskTemplateIDMarker(TemplateDocsSet), Spec: "update docs"},
	}
}

// emptyDiffVerifyFor fails the docs task with a per-attempt summary (identical
// summaries would trip the no-retry hold first) and the sibling when
// failSibling is set; everything else passes. Asked about a "nothing to
// document" claim, it agrees.
func emptyDiffVerifyFor(title, summary string, failSibling bool) VerifyFn {
	return func(ctx context.Context, _ *PRD, task *Task) (VerificationResult, error) {
		if NothingToDocumentClaim(ctx) != "" {
			return VerificationResult{OK: true, Summary: "checker: nothing to document"}, nil
		}
		if task.Title == title {
			return VerificationResult{OK: false, Summary: fmt.Sprintf("%s (attempt %d)", summary, len(task.Attempts)+1)}, nil
		}
		if failSibling {
			return VerificationResult{OK: false, Summary: fmt.Sprintf("tests still fail (attempt %d)", len(task.Attempts)+1)}, nil
		}
		return VerificationResult{OK: true, Summary: "tests pass"}, nil
	}
}

func runDocsSetCase(t *testing.T, siblingStatus TaskStatus, summary string, failSibling bool) (*Manager, *PRD, *Task) {
	t.Helper()
	m, api := newFailureEscalationFixture(t, t.TempDir())
	prd := newHoldPRD(t, m, docsSetTestTasks(siblingStatus), nil)
	var spawns escalationSpawnLog
	title := "Docs set " + TaskTemplateIDMarker(TemplateDocsSet)
	runEscalationPRD(t, m, api, prd, &spawns, emptyDiffVerifyFor(title, summary, failSibling))
	return m, prd, taskByTitle(t, m, prd.ID, title)
}

func TestDocsSetEmptyDiffCompletedWithNote(t *testing.T) {
	m, prd, task := runDocsSetCase(t, TaskCompleted, emptyDiffTestSummary, false)
	if task.Status != TaskCompleted {
		t.Fatalf("task status = %q, want completed", task.Status)
	}
	if want := "nothing to document: "; !strings.HasPrefix(task.Error, want) || !strings.Contains(task.Error, emptyDiffSummaryFragment) {
		t.Fatalf("note = %q, want prefix %q carrying the verifier summary", task.Error, want)
	}
	got, _ := m.Store().GetPRD(prd.ID)
	if got.Status == PRDBlocked || m.reviewHeldTaskID(got) != "" {
		t.Fatalf("Automaton status = %q, want not blocked or held", got.Status)
	}
	if got.Status != PRDCompleted {
		t.Fatalf("Automaton status = %q, want completed", got.Status)
	}
}

func TestDocsSetEmptyDiffSiblingsIncomplete(t *testing.T) {
	_, _, task := runDocsSetCase(t, TaskPending, emptyDiffTestSummary, true)
	if task.Status == TaskCompleted {
		t.Fatalf("task completed with an incomplete sibling")
	}
	if task.Status != TaskReviewNeeded {
		t.Fatalf("task status = %q, want %q", task.Status, TaskReviewNeeded)
	}
}

func TestDocsSetOtherFailureStillHeld(t *testing.T) {
	_, _, task := runDocsSetCase(t, TaskCompleted, "tests still fail", false)
	if task.Status != TaskReviewNeeded {
		t.Fatalf("task status = %q, want %q", task.Status, TaskReviewNeeded)
	}
}

// TestDocsSetClaimCheckerSaysNoIsHeld: the "nothing to document" claim is put
// to the AI checker; a no, or a checker that errors, holds the task.
func TestDocsSetClaimCheckerSaysNoIsHeld(t *testing.T) {
	title := "Docs set " + TaskTemplateIDMarker(TemplateDocsSet)
	for name, answer := range map[string]func() (VerificationResult, error){
		"says no": func() (VerificationResult, error) {
			return VerificationResult{OK: false, Summary: "checker: the docs need an update"}, nil
		},
		"errors": func() (VerificationResult, error) {
			return VerificationResult{OK: true}, errors.New("checker unavailable")
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, api := newFailureEscalationFixture(t, t.TempDir())
			prd := newHoldPRD(t, m, docsSetTestTasks(TaskCompleted), nil)
			var spawns escalationSpawnLog
			base := emptyDiffVerifyFor(title, emptyDiffTestSummary, false)
			var asked []string
			var mu sync.Mutex
			runEscalationPRD(t, m, api, prd, &spawns, func(ctx context.Context, p *PRD, tk *Task) (VerificationResult, error) {
				if claim := NothingToDocumentClaim(ctx); claim != "" {
					mu.Lock()
					asked = append(asked, claim)
					mu.Unlock()
					return answer()
				}
				return base(ctx, p, tk)
			})
			task := taskByTitle(t, m, prd.ID, title)
			if task.Status != TaskReviewNeeded {
				t.Fatalf("task status = %q, want %q", task.Status, TaskReviewNeeded)
			}
			if got, _ := m.Store().GetPRD(prd.ID); got.Status == PRDCompleted {
				t.Fatal("Automaton completed without the checker's yes")
			}
			mu.Lock()
			defer mu.Unlock()
			if len(asked) != 1 || !strings.Contains(asked[0], emptyDiffSummaryFragment) {
				t.Fatalf("the checker was asked %d times with %q, want once with the claim", len(asked), asked)
			}
		})
	}
}
