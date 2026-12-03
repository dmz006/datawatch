package autonomous

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// Source: CHANGELOG.md [Unreleased] Added, bug-intake retry entry (no how-to yet).
func TestSrcIntakeRetriesThenReportsExhausted(t *testing.T) {
	m := freshDefectIntakeManager(t)
	fi := &fakeDefectIntake{err: errors.New("bugs stage unavailable")}
	m.SetDefectIntake(fi)
	m.SetDefectIntakeAutomation("Bugs")

	since := time.Now().Add(-time.Minute)
	got := filedDefectIntake(t, m, defectIntakeBugSpec)
	rec := recordedDefectIntake(t, got)
	if rec.Outcome != DefectIntakeError {
		t.Fatalf("recorded outcome = %q; want %q for a failing offer", rec.Outcome, DefectIntakeError)
	}
	if rec.Attempts != 1 {
		t.Fatalf("Attempts after the first failed offer = %d; want 1", rec.Attempts)
	}
	later := rec.At.Add(time.Hour)

	if retried, exhausted := retryDefects(t, m, since, later, 0, time.Minute); len(retried)+len(exhausted) != 0 {
		t.Fatalf("maxAttempts 0 retried %v exhausted %v; want nothing", retried, exhausted)
	}
	if retried, exhausted := retryDefects(t, m, since, later, 3, 0); len(retried)+len(exhausted) != 0 {
		t.Fatalf("wait 0 retried %v exhausted %v; want nothing", retried, exhausted)
	}
	if len(fi.calls) != 1 {
		t.Fatalf("Offer calls before any retry = %d; want 1", len(fi.calls))
	}

	if retried, _ := retryDefects(t, m, since, rec.At.Add(time.Second), 3, time.Minute); len(retried) != 0 {
		t.Fatalf("retried %v before wait elapsed; want none", retried)
	}

	retried, exhausted := retryDefects(t, m, since, later, 2, time.Minute)
	if !slices.Equal(retried, []string{got.ID}) || len(exhausted) != 0 {
		t.Fatalf("first retry: retried %v exhausted %v; want retried [%s]", retried, exhausted, got.ID)
	}
	if len(fi.calls) != 2 {
		t.Fatalf("Offer calls after one retry = %d; want 2", len(fi.calls))
	}
	if rec := recordedDefectIntake(t, got); rec.Attempts != 2 {
		t.Fatalf("Attempts after the retry failed again = %d; want 2", rec.Attempts)
	}

	retried, exhausted = retryDefects(t, m, since, later, 2, time.Minute)
	if len(retried) != 0 || !slices.Equal(exhausted, []string{got.ID}) {
		t.Fatalf("at the limit: retried %v exhausted %v; want exhausted [%s] and no retry", retried, exhausted, got.ID)
	}
	if len(fi.calls) != 2 {
		t.Fatalf("Offer calls at the limit = %d; want still 2", len(fi.calls))
	}

	backlog := filedDefectIntake(t, m, defectIntakeBugSpec)
	if rec := recordedDefectIntake(t, backlog); rec.Outcome != DefectIntakeError {
		t.Fatalf("backlog outcome = %q; want %q", rec.Outcome, DefectIntakeError)
	}
	since = time.Now().Add(time.Hour)
	if retried, exhausted := retryDefects(t, m, since, later.Add(time.Hour), 5, time.Minute); len(retried)+len(exhausted) != 0 {
		t.Fatalf("filings before since were acted on: retried %v exhausted %v", retried, exhausted)
	}

	okSince := time.Now().Add(-time.Minute)
	fresh := filedDefectIntake(t, m, defectIntakeBugSpec)
	freshRec := recordedDefectIntake(t, fresh)
	if freshRec.Outcome != DefectIntakeError || freshRec.Attempts != 1 {
		t.Fatalf("fresh filing: outcome %q attempts %d; want error with 1 attempt", freshRec.Outcome, freshRec.Attempts)
	}
	fi.err = nil
	retried, _ = retryDefects(t, m, okSince, freshRec.At.Add(time.Hour), 5, time.Minute)
	if !slices.Contains(retried, fresh.ID) {
		t.Fatalf("a failed filing after a fixed intake was not retried: %v", retried)
	}
	offeredRec := recordedDefectIntake(t, fresh)
	if offeredRec.Outcome != DefectIntakeOffered {
		t.Fatalf("outcome after a successful retry = %q; want %q", offeredRec.Outcome, DefectIntakeOffered)
	}
	if offeredRec.Attempts != 1 {
		t.Fatalf("Attempts after a successful retry = %d; want 1 (a success keeps the count)", offeredRec.Attempts)
	}
	calls := len(fi.calls)
	if retried, exhausted := retryDefects(t, m, okSince, freshRec.At.Add(2*time.Hour), 5, time.Minute); len(retried)+len(exhausted) != 0 {
		t.Fatalf("an offered defect was retried or exhausted: %v %v", retried, exhausted)
	}
	if len(fi.calls) != calls {
		t.Fatalf("an offered defect was offered again: calls %d -> %d", calls, len(fi.calls))
	}
}

func retryDefects(t *testing.T, m *Manager, since, now time.Time, maxAttempts int, wait time.Duration) (retried, exhausted []string) {
	t.Helper()
	retried, exhausted, err := m.RetryFailedDefectIntakes(since, now, maxAttempts, wait)
	if err != nil {
		t.Fatalf("RetryFailedDefectIntakes: %v", err)
	}
	return retried, exhausted
}
