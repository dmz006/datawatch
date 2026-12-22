package autonomous

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

// On a real daemon every empty-diff attempt reports the same text, which also
// means "another attempt cannot help". The docs set task's "nothing to
// document" claim must still reach the AI checker: its yes completes the task,
// anything else holds it.
func TestDocsSetSameEmptyDiffTextStillAsksTheChecker(t *testing.T) {
	title := "Docs set " + TaskTemplateIDMarker(TemplateDocsSet)
	for name, c := range map[string]struct {
		answer VerificationResult
		err    error
		want   TaskStatus
	}{
		"yes":    {answer: VerificationResult{OK: true, Summary: "checker: nothing to document"}, want: TaskCompleted},
		"no":     {answer: VerificationResult{OK: false, Summary: "checker: the docs need an update"}, want: TaskReviewNeeded},
		"errors": {answer: VerificationResult{OK: true}, err: errors.New("checker unavailable"), want: TaskReviewNeeded},
	} {
		t.Run(name, func(t *testing.T) {
			m, api := newFailureEscalationFixture(t, t.TempDir())
			prd := newHoldPRD(t, m, docsSetTestTasks(TaskCompleted), nil)
			var spawns escalationSpawnLog
			var mu sync.Mutex
			var asked []string
			runEscalationPRD(t, m, api, prd, &spawns, func(ctx context.Context, _ *PRD, tk *Task) (VerificationResult, error) {
				if claim := NothingToDocumentClaim(ctx); claim != "" {
					mu.Lock()
					asked = append(asked, claim)
					mu.Unlock()
					return c.answer, c.err
				}
				if tk.Title == title {
					return VerificationResult{OK: false, Summary: emptyDiffTestSummary}, nil
				}
				return VerificationResult{OK: true, Summary: "tests pass"}, nil
			})
			task := taskByTitle(t, m, prd.ID, title)
			mu.Lock()
			defer mu.Unlock()
			if len(asked) != 1 || !strings.Contains(asked[0], emptyDiffSummaryFragment) {
				t.Fatalf("the checker was asked %d times with %q, want once with the claim (task %s)", len(asked), asked, task.Status)
			}
			if task.Status != c.want {
				t.Fatalf("task status = %q, want %q", task.Status, c.want)
			}
			// Source: the card's failed_check rule, "verifier" for a verifier judgment.
			if last := lastTaskAttempt(task); last == nil || last.FailedCheck != "verifier" {
				t.Fatalf("last failed attempt = %+v, want failed_check verifier", last)
			}
			got, _ := m.Store().GetPRD(prd.ID)
			if c.want == TaskCompleted {
				if got.Status != PRDCompleted || m.reviewHeldTaskID(got) != "" {
					t.Fatalf("Automaton status = %q, want completed with no hold", got.Status)
				}
				if !strings.HasPrefix(task.Error, nothingToDocumentNotePrefix) || task.FailureReason != nil {
					t.Fatalf("note = %q, failure reason = %+v, want the note and no failure", task.Error, task.FailureReason)
				}
				return
			}
			if got.Status == PRDCompleted {
				t.Fatal("Automaton completed without the checker's yes")
			}
		})
	}
}
