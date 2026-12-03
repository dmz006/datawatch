package autonomous

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

type hookedDefectIntake struct {
	fakeDefectIntake
	during func()
}

func (h *hookedDefectIntake) Offer(ctx context.Context, d Defect) error {
	if h.during != nil {
		h.during()
	}
	return h.fakeDefectIntake.Offer(ctx, d)
}

type retrySaveRig struct {
	t       *testing.T
	dir     string
	id      string
	since   time.Time
	fi      *hookedDefectIntake
	m       *Manager
	blocked bool
}

func newRetrySaveRig(t *testing.T) *retrySaveRig {
	t.Helper()
	r := &retrySaveRig{t: t, dir: t.TempDir(), since: time.Now().Add(-time.Minute), fi: &hookedDefectIntake{}}
	r.fi.err = errors.New("bugs stage unavailable")
	r.restart()
	prd, err := r.m.CreatePRD(defectIntakeBugSpec, t.TempDir(), "opencode", "", EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	r.id = prd.ID
	return r
}

func (r *retrySaveRig) restart() {
	r.t.Helper()
	m, err := NewManager(r.dir, DefaultConfig(), nil)
	if err != nil {
		r.t.Fatal(err)
	}
	m.SetDefectIntake(r.fi)
	m.SetDefectIntakeAutomation("Bugs")
	r.m = m
}

func (r *retrySaveRig) block() { r.blockRecord(r.id) }

func (r *retrySaveRig) blockRecord(id string) {
	r.t.Helper()
	path := filepath.Join(r.m.store.recordsDir(), recordName(id)+".json")
	if err := os.Rename(path, path+".kept"); err != nil {
		r.t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		r.t.Fatal(err)
	}
	r.blocked = true
}

func (r *retrySaveRig) unblock() {
	r.t.Helper()
	if !r.blocked {
		r.t.Fatal("record was never blocked")
	}
	path := filepath.Join(r.m.store.recordsDir(), recordName(r.id)+".json")
	if err := os.Remove(path); err != nil {
		r.t.Fatal(err)
	}
	if err := os.Rename(path+".kept", path); err != nil {
		r.t.Fatal(err)
	}
	r.blocked = false
}

func (r *retrySaveRig) retry(max int) ([]string, []string, error) {
	return r.m.RetryFailedDefectIntakes(r.since, time.Now().Add(time.Hour), max, time.Minute)
}

func (r *retrySaveRig) wantRecord(outcome string, attempts int) DefectIntakeRecord {
	r.t.Helper()
	prd, ok := r.m.store.SnapshotPRD(r.id)
	if !ok {
		r.t.Fatalf("automaton %s is gone", r.id)
	}
	rec := recordedDefectIntake(r.t, prd)
	if rec.Outcome != outcome || rec.Attempts != attempts {
		r.t.Fatalf("record = %s with %d attempts; want %s with %d", rec.Outcome, rec.Attempts, outcome, attempts)
	}
	return *rec
}

// Source: CHANGELOG.md [Unreleased] Added, bug-intake retry entry (no how-to yet).
func TestSrcIntakeRetryDoesNotOfferOrCountWhenTheSaveFails(t *testing.T) {
	r := newRetrySaveRig(t)
	before := r.wantRecord(DefectIntakeError, 1)
	r.block()
	for range 3 {
		retried, exhausted, err := r.retry(2)
		if err == nil || len(retried)+len(exhausted) != 0 {
			t.Fatalf("with the save failing: retried %v exhausted %v err %v; want only an error", retried, exhausted, err)
		}
	}
	if len(r.fi.calls) != 1 {
		t.Fatalf("Offer calls = %d; want 1: nothing may be offered unsaved", len(r.fi.calls))
	}
	if after := r.wantRecord(DefectIntakeError, 1); !after.At.Equal(before.At) {
		t.Fatalf("record time moved from %v to %v", before.At, after.At)
	}
	r.unblock()
	if _, err := r.m.store.CreatePRD("another", t.TempDir(), "", "", EffortNormal); err != nil {
		t.Fatal(err)
	}
	r.restart()
	saved := r.wantRecord(DefectIntakeError, 1)
	retried, _, err := r.m.RetryFailedDefectIntakes(r.since, saved.At.Add(time.Minute), 2, time.Minute)
	if err != nil || !slices.Equal(retried, []string{r.id}) {
		t.Fatalf("disk back, exactly the wait later: retried %v err %v; want [%s]", retried, err, r.id)
	}
}

func TestSrcIntakeRetryLimitHoldsWhenTheResultSaveFails(t *testing.T) {
	r := newRetrySaveRig(t)
	r.restart()
	r.wantRecord(DefectIntakeError, 1)
	r.fi.during = r.block
	retried, _, err := r.retry(2)
	if err == nil || len(retried) != 0 {
		t.Fatalf("result save failed: retried %v err %v; want an error and nothing counted as retried", retried, err)
	}
	r.wantRecord(DefectIntakeError, 2)
	r.unblock()
	r.fi.during = nil
	if retried, exhausted, err := r.retry(2); err != nil || len(retried) != 0 || !slices.Equal(exhausted, []string{r.id}) {
		t.Fatalf("same process: retried %v exhausted %v err %v; want exhausted only", retried, exhausted, err)
	}
	for range 3 {
		r.restart()
		r.wantRecord(DefectIntakeError, 2)
		retried, exhausted, err := r.retry(2)
		if err != nil || len(retried) != 0 || !slices.Equal(exhausted, []string{r.id}) {
			t.Fatalf("after restart: retried %v exhausted %v err %v; want exhausted only", retried, exhausted, err)
		}
	}
	if len(r.fi.calls) != 2 {
		t.Fatalf("Offer calls = %d; want 2, the limit", len(r.fi.calls))
	}
}

func TestSrcIntakeOfferedButUnsavedIsNotOfferedAgain(t *testing.T) {
	r := newRetrySaveRig(t)
	r.fi.err = nil
	r.fi.during = r.block
	retried, exhausted, err := r.retry(2)
	if err == nil || len(retried)+len(exhausted) != 0 {
		t.Fatalf("offered, save failed: retried %v exhausted %v err %v; want only an error", retried, exhausted, err)
	}
	r.wantRecord(DefectIntakeError, 2)
	r.fi.during = nil
	retried, exhausted, err = r.retry(2)
	if err == nil || len(retried)+len(exhausted) != 0 {
		t.Fatalf("still failing: retried %v exhausted %v err %v; want only an error", retried, exhausted, err)
	}
	r.wantRecord(DefectIntakeError, 2)
	r.unblock()
	retried, exhausted, err = r.retry(2)
	if err != nil || len(retried)+len(exhausted) != 0 {
		t.Fatalf("disk back: retried %v exhausted %v err %v; want the offered record saved quietly", retried, exhausted, err)
	}
	if len(r.fi.calls) != 2 {
		t.Fatalf("Offer calls = %d; want 2: an offered defect is never offered again", len(r.fi.calls))
	}
	r.restart()
	r.wantRecord(DefectIntakeOffered, 1)
}

func TestSrcIntakeRetryRestoresItsRecordWhenAnotherRecordFailsToSave(t *testing.T) {
	r := newRetrySaveRig(t)
	other, err := r.m.store.CreatePRD("another", t.TempDir(), "", "", EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	r.blockRecord(other.ID)
	if err := r.m.store.SavePRD(other); err == nil {
		t.Fatal("the other record saved although blocked")
	}
	if _, _, err := r.retry(2); err == nil {
		t.Fatal("retry reported no error while a save failed")
	}
	if len(r.fi.calls) != 1 {
		t.Fatalf("Offer calls = %d; want 1", len(r.fi.calls))
	}
	r.wantRecord(DefectIntakeError, 1)
	r.restart()
	r.wantRecord(DefectIntakeError, 1)
}
