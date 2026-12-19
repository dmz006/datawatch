package autonomous

import (
	"path/filepath"
	"testing"
)

func oldBlockedStore(t *testing.T) *Store {
	t.Helper()
	st := newFinishTimeStore(t)
	if err := st.SavePRD(&PRD{ID: "p1", Status: PRDBlocked, BlockedReason: "to be removed"}); err != nil {
		t.Fatal(err)
	}
	if !st.MutatePRD("p1", func(p *PRD) bool { p.BlockedReason = ""; return true }) {
		t.Fatal("could not write the old record")
	}
	reopened, err := NewStore(filepath.Dir(st.dir))
	if err != nil {
		t.Fatal(err)
	}
	return reopened
}

func wantStillBlockedWithNoReason(t *testing.T, st *Store, title string) {
	t.Helper()
	reopened, err := NewStore(filepath.Dir(st.dir))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reopened.GetPRD("p1")
	if !ok {
		t.Fatal("p1 missing after reopen")
	}
	if got.Status != PRDBlocked || got.BlockedReason != "" || got.Title != title {
		t.Errorf("stored = %s / %q / %q, want blocked / \"\" / %q", got.Status, got.BlockedReason, got.Title, title)
	}
}

// Source: audit/true-done/plan-v7.md section 3, "Stored records": the upgrade rewrites no stored record,
// so an old blocked record with no reason must still save.
func TestOldBlockedRecordWithNoReasonCanBeSaved(t *testing.T) {
	t.Run("SavePRD", func(t *testing.T) {
		st := oldBlockedStore(t)
		p, _ := st.GetPRD("p1")
		for _, title := range []string{"first", "second"} {
			p.Title = title
			if err := st.SavePRD(p); err != nil {
				t.Fatalf("save %s: %v", title, err)
			}
		}
		wantStillBlockedWithNoReason(t, st, "second")
	})
	t.Run("CommitPRDIfRev", func(t *testing.T) {
		st := oldBlockedStore(t)
		rev, _ := st.PRDRev("p1")
		if err := st.CommitPRDIfRev("p1", rev, func(p *PRD) bool { p.Title = "committed"; return true }); err != nil {
			t.Fatal(err)
		}
		wantStillBlockedWithNoReason(t, st, "committed")
	})
	t.Run("blocking again after leaving needs a reason", func(t *testing.T) {
		st := oldBlockedStore(t)
		p, _ := st.GetPRD("p1")
		p.Status = PRDRunning
		if err := st.SavePRD(p); err != nil {
			t.Fatal(err)
		}
		p.Status = PRDBlocked
		if err := st.SavePRD(p); err == nil {
			t.Error("change into blocked with no reason was saved")
		}
	})
	t.Run("a stored reason cannot be removed", func(t *testing.T) {
		st := newFinishTimeStore(t)
		if err := st.SavePRD(&PRD{ID: "p1", Status: PRDBlocked, BlockedReason: "guardrail blocked"}); err != nil {
			t.Fatal(err)
		}
		p, _ := st.GetPRD("p1")
		p.BlockedReason = ""
		if err := st.SavePRD(p); err == nil {
			t.Error("a blocked Automaton lost its reason on save")
		}
	})
	t.Run("a stored reason cannot be removed by CommitPRDIfRev", func(t *testing.T) {
		st := newFinishTimeStore(t)
		if err := st.SavePRD(&PRD{ID: "p1", Status: PRDBlocked, BlockedReason: "guardrail blocked"}); err != nil {
			t.Fatal(err)
		}
		rev, _ := st.PRDRev("p1")
		if err := st.CommitPRDIfRev("p1", rev, func(p *PRD) bool { p.BlockedReason = ""; return true }); err == nil {
			t.Error("a blocked Automaton lost its reason on commit")
		}
		if got, _ := st.GetPRD("p1"); got.BlockedReason != "guardrail blocked" {
			t.Errorf("reason after the refused commit = %q, want it kept", got.BlockedReason)
		}
	})
	t.Run("a blocked Automaton with a reason saves again and leaving blocked clears it", func(t *testing.T) {
		st := newFinishTimeStore(t)
		if err := st.SavePRD(&PRD{ID: "p1", Status: PRDBlocked, BlockedReason: "guardrail blocked"}); err != nil {
			t.Fatal(err)
		}
		p, _ := st.GetPRD("p1")
		p.Title = "renamed"
		if err := st.SavePRD(p); err != nil {
			t.Fatalf("save of a blocked Automaton with a reason: %v", err)
		}
		p.Status, p.BlockedReason = PRDRunning, ""
		if err := st.SavePRD(p); err != nil {
			t.Fatalf("leaving blocked: %v", err)
		}
		again, _ := st.GetPRD("p1")
		if again.Status != PRDRunning || again.Title != "renamed" {
			t.Errorf("stored = %s / %q, want running / renamed", again.Status, again.Title)
		}
	})
	t.Run("a new Automaton is still refused", func(t *testing.T) {
		st := oldBlockedStore(t)
		if err := st.SavePRD(&PRD{ID: "p2", Status: PRDBlocked}); err == nil {
			t.Error("a new Automaton blocked with no reason was saved")
		}
	})
}
