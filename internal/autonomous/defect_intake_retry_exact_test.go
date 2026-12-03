package autonomous

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

type intakeByTitle struct {
	calls []string
	fail  map[string]error
	after func(id string)
}

func (f *intakeByTitle) Offer(_ context.Context, d Defect) error {
	f.calls = append(f.calls, d.ID)
	if f.after != nil {
		f.after(d.ID)
	}
	return f.fail[d.ID]
}

func intakeRecordIs(t *testing.T, got *DefectIntakeRecord, outcome, automation, message string, attempts int, notBefore time.Time) {
	t.Helper()
	if got == nil {
		t.Fatal("no record")
	}
	if got.Outcome != outcome || got.Automation != automation || got.Message != message || got.Attempts != attempts {
		t.Fatalf("record = %+v, want %q %q %q with %d attempts", *got, outcome, automation, message, attempts)
	}
	if got.At.Before(notBefore) || got.At.After(time.Now()) {
		t.Fatalf("record time %v is not from this step (after %v)", got.At, notBefore)
	}
}

func intakeSaved(t *testing.T, dir, id string) *PRD {
	t.Helper()
	m, err := NewManager(dir, DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := m.Store().GetPRD(id)
	if !ok {
		t.Fatalf("automaton %s not saved", id)
	}
	return p
}

// Source: CHANGELOG.md [Unreleased] Added, bug-intake retry entry (no how-to yet).
func TestSrcIntakeEveryOutcomeRecordsExactlyAndSaves(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		spec, automation             string
		intake                       DefectIntake
		outcome, recorded, message   string
		attemptsFirst, attemptsAgain int
	}{
		{"not a bug", defectIntakeFeatureSpec, "Bugs", &fakeDefectIntake{}, "skipped", "Bugs", "", 0, 0},
		{"no automation named", defectIntakeBugSpec, "", &fakeDefectIntake{}, "not_configured", "", "", 0, 0},
		{"no intake", defectIntakeBugSpec, "Bugs", nil, "error", "Bugs", "no defect intake is installed", 1, 2},
		{"offer fails", defectIntakeBugSpec, "Bugs", &fakeDefectIntake{err: errors.New("stage gone")}, "error", "Bugs", "stage gone", 1, 2},
		{"offered", defectIntakeBugSpec, "Bugs", &fakeDefectIntake{}, "offered", "Bugs", "", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			m, err := NewManager(dir, DefaultConfig(), nil)
			if err != nil {
				t.Fatal(err)
			}
			m.SetDefectIntake(tc.intake)
			m.SetDefectIntakeAutomation(tc.automation)
			before := time.Now()
			prd := filedDefectIntake(t, m, tc.spec)
			intakeRecordIs(t, prd.DefectIntake, tc.outcome, tc.recorded, tc.message, tc.attemptsFirst, before)
			saved := intakeSaved(t, dir, prd.ID)
			intakeRecordIs(t, saved.DefectIntake, tc.outcome, tc.recorded, tc.message, tc.attemptsFirst, before)

			first := prd.DefectIntake
			again := time.Now()
			m.intakeDefect(prd)
			if tc.outcome == "offered" {
				if prd.DefectIntake != first {
					t.Fatal("an offered record was written again")
				}
				return
			}
			intakeRecordIs(t, prd.DefectIntake, tc.outcome, tc.recorded, tc.message, tc.attemptsAgain, again)
			saved = intakeSaved(t, dir, prd.ID)
			intakeRecordIs(t, saved.DefectIntake, tc.outcome, tc.recorded, tc.message, tc.attemptsAgain, again)
		})
	}
}

func TestSrcIntakeParentMemberIsSkippedWithItsOwner(t *testing.T) {
	h, _ := newControlHarness(t, 3)
	a := insertDraft(t, h)
	h.m.SetDefectIntake(&fakeDefectIntake{})
	h.m.SetDefectIntakeAutomation("intake")
	joined := unlinkedChild(t, h.m)
	h.m.store.WithLock(func() { joined.Spec = defectIntakeBugSpec })
	h.m.inheritFromParent(joined, h.prds[0], childExplicit{})
	h.m.store.WithLock(func() { joined.ParentPRDID = h.prds[0].ID })
	before := time.Now()
	h.m.intakeDefect(joined)
	intakeRecordIs(t, joined.DefectIntake, "skipped", "intake",
		"already a member of Automation "+a.ID+" through its parent", 0, before)
}

func TestSrcIntakeCountStaysThroughASuccessAndASkip(t *testing.T) {
	m := freshDefectIntakeManager(t)
	fi := &fakeDefectIntake{err: errors.New("down")}
	m.SetDefectIntake(fi)
	m.SetDefectIntakeAutomation("Bugs")
	prd := filedDefectIntake(t, m, defectIntakeBugSpec)
	m.intakeDefect(prd)
	m.SetDefectIntakeAutomation("")
	m.intakeDefect(prd)
	if got := prd.DefectIntake; got.Outcome != "not_configured" || got.Attempts != 2 {
		t.Fatalf("record = %+v, want the two failures kept", *got)
	}
	m.SetDefectIntakeAutomation("Bugs")
	fi.err = nil
	m.intakeDefect(prd)
	if got := prd.DefectIntake; got.Outcome != "offered" || got.Attempts != 2 {
		t.Fatalf("record = %+v, want offered with the two failures kept", *got)
	}
}

func TestSrcIntakeRetryActsOnErrorRecordsAfterTheStartOnly(t *testing.T) {
	m := freshDefectIntakeManager(t)
	fi := &fakeDefectIntake{err: errors.New("down")}
	m.SetDefectIntake(fi)
	m.SetDefectIntakeAutomation("Bugs")
	prd := filedDefectIntake(t, m, defectIntakeBugSpec)
	later := time.Now().Add(time.Hour)
	since := prd.CreatedAt.Add(-time.Nanosecond)
	quiet := func(why string, since time.Time, max int, wait time.Duration) {
		t.Helper()
		calls := len(fi.calls)
		retried, exhausted, err := m.RetryFailedDefectIntakes(since, later, max, wait)
		if err != nil || retried != nil || exhausted != nil || len(fi.calls) != calls {
			t.Fatalf("%s: retried %v exhausted %v err %v offers %d->%d", why, retried, exhausted, err, calls, len(fi.calls))
		}
	}
	quiet("created exactly at the start", prd.CreatedAt, 5, time.Minute)
	quiet("created exactly at the start, at the limit", prd.CreatedAt, 1, time.Minute)
	quiet("zero attempts", since, 0, time.Minute)
	quiet("negative attempts", since, -1, time.Minute)
	quiet("zero wait", since, 1, 0)
	quiet("negative wait", since, 1, -time.Second)
	for _, outcome := range []string{"skipped", "not_configured", "offered"} {
		m.store.WithLock(func() {
			prd.DefectIntake = &DefectIntakeRecord{Outcome: outcome, Attempts: 1, At: time.Now().Add(-time.Hour)}
		})
		quiet("outcome "+outcome+" below the limit", since, 5, time.Minute)
		quiet("outcome "+outcome+" at the limit", since, 1, time.Minute)
	}
	m.store.WithLock(func() {
		prd.DefectIntake = &DefectIntakeRecord{Outcome: "error", Attempts: 7, At: time.Now()}
	})
	retried, exhausted, err := m.RetryFailedDefectIntakes(since, later, 5, time.Minute)
	if err != nil || retried != nil || !slices.Equal(exhausted, []string{prd.ID}) {
		t.Fatalf("past the limit: retried %v exhausted %v err %v", retried, exhausted, err)
	}
}

func TestSrcIntakeRetryWaitIsMeasuredFromTheGivenTime(t *testing.T) {
	m := freshDefectIntakeManager(t)
	fi := &fakeDefectIntake{err: errors.New("down")}
	m.SetDefectIntake(fi)
	m.SetDefectIntakeAutomation("Bugs")
	prd := filedDefectIntake(t, m, defectIntakeBugSpec)
	since := prd.CreatedAt.Add(-time.Second)
	at := prd.DefectIntake.At
	retried, exhausted, err := m.RetryFailedDefectIntakes(since, at.Add(time.Hour-time.Nanosecond), 5, time.Hour)
	if err != nil || retried != nil || exhausted != nil || len(fi.calls) != 1 {
		t.Fatalf("one nanosecond early: %v %v %v", retried, exhausted, err)
	}
	retried, exhausted, err = m.RetryFailedDefectIntakes(since, at.Add(time.Hour), 5, time.Hour)
	if err != nil || !slices.Equal(retried, []string{prd.ID}) || exhausted != nil || len(fi.calls) != 2 {
		t.Fatalf("exactly the wait: %v %v %v", retried, exhausted, err)
	}
}

func TestSrcIntakeRetrySavesANewAttemptBeforeTheOffer(t *testing.T) {
	r := newRetrySaveRig(t)
	old := time.Now().Add(-48 * time.Hour)
	r.m.store.MutatePRD(r.id, func(p *PRD) bool { p.DefectIntake.At = old; return true })
	started := time.Now()
	var during *DefectIntakeRecord
	r.fi.during = func() {
		during = intakeSaved(t, r.dir, r.id).DefectIntake
	}
	r.fi.err = errors.New("still down")
	if _, _, err := r.retry(5); err != nil {
		t.Fatal(err)
	}
	intakeRecordIs(t, during, "error", "Bugs", "bugs stage unavailable", 2, started)
	intakeRecordIs(t, intakeSaved(t, r.dir, r.id).DefectIntake, "error", "Bugs", "still down", 2, during.At)
}

func TestSrcIntakeRetryUnsavedResultHoldsTheWaitFromTheAttempt(t *testing.T) {
	r := newRetrySaveRig(t)
	old := time.Now().Add(-48 * time.Hour)
	r.m.store.MutatePRD(r.id, func(p *PRD) bool { p.DefectIntake.At = old; return true })
	started := time.Now()
	r.fi.during = r.block
	_, _, err := r.retry(5)
	if err == nil || !strings.HasPrefix(err.Error(), "save defect intake record of "+r.id+": ") || errors.Unwrap(err) == nil {
		t.Fatalf("error = %v, want the save error named with the automaton and wrapped", err)
	}
	held := r.wantRecord("error", 2)
	if held.At.Before(started) {
		t.Fatalf("the saved attempt kept the old time %v", held.At)
	}
	r.unblock()
	r.fi.during = nil
	retried, _, err := r.m.RetryFailedDefectIntakes(r.since, held.At.Add(time.Hour-time.Nanosecond), 5, time.Hour)
	if err != nil || retried != nil || len(r.fi.calls) != 2 {
		t.Fatalf("inside the wait of the unsaved attempt: retried %v err %v offers %d", retried, err, len(r.fi.calls))
	}
}

func TestSrcIntakeRetrySaveErrorKeepsWhatThePassAlreadyDid(t *testing.T) {
	r := newRetrySaveRig(t)
	fi := &intakeByTitle{fail: map[string]error{}}
	file := func() string {
		time.Sleep(time.Millisecond)
		prd, err := r.m.CreatePRD(defectIntakeBugSpec, t.TempDir(), "opencode", "", EffortNormal)
		if err != nil {
			t.Fatal(err)
		}
		return prd.ID
	}
	blockedID := r.id
	exhaustedID := file()
	retriedID := file()
	r.m.store.MutatePRD(exhaustedID, func(p *PRD) bool { p.DefectIntake.Attempts = 9; return true })
	fi.fail[retriedID] = errors.New("down")
	r.m.SetDefectIntake(fi)
	r.blockRecord(blockedID)
	retried, exhausted, err := r.retry(5)
	if err == nil || !slices.Equal(retried, []string{retriedID}) || !slices.Equal(exhausted, []string{exhaustedID}) {
		t.Fatalf("retried %v exhausted %v err %v; want %s and %s with the error", retried, exhausted, err, retriedID, exhaustedID)
	}
	if !slices.Equal(fi.calls, []string{retriedID}) {
		t.Fatalf("offers = %v", fi.calls)
	}
}

func TestSrcIntakeRetryHeldOfferIsSavedAndNotCountedAsARetry(t *testing.T) {
	r := newRetrySaveRig(t)
	r.fi.err = nil
	r.fi.during = r.block
	if _, _, err := r.retry(5); err == nil {
		t.Fatal("want the save error")
	}
	r.unblock()
	r.fi.during = nil
	retried, exhausted, err := r.retry(1)
	if err != nil || retried != nil || exhausted != nil {
		t.Fatalf("retried %v exhausted %v err %v; want nothing listed", retried, exhausted, err)
	}
	if got := intakeSaved(t, r.dir, r.id).DefectIntake; got.Outcome != "offered" || got.Attempts != 1 || got.Automation != "Bugs" || got.Message != "" {
		t.Fatalf("saved = %+v", *got)
	}
}

func TestSrcIntakeAttemptsSavedFieldName(t *testing.T) {
	with, err := json.Marshal(DefectIntakeRecord{Outcome: "error", Attempts: 3})
	if err != nil {
		t.Fatal(err)
	}
	without, err := json.Marshal(DefectIntakeRecord{Outcome: "offered"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(with), `"attempts":3`) || strings.Contains(string(without), "attempts") {
		t.Fatalf("saved forms = %s and %s", with, without)
	}
}

func TestSrcIntakeRetrySaveErrorCarriesItsCause(t *testing.T) {
	r := newRetrySaveRig(t)
	r.m.store.SavePRDFailHook = func(*PRD) bool { return true }
	_, _, err := r.retry(5)
	want := "save defect intake record of " + r.id + ": SavePRD: forced failure (test hook)"
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
}
