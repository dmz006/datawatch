package autonomous

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/statuslog"
)

func openAutomationStatusLog(t *testing.T) *statuslog.Log {
	t.Helper()
	log, err := statuslog.Open(filepath.Join(t.TempDir(), "automation-history.log"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	return log
}

func statusEntries(t *testing.T, log *statuslog.Log, level statuslog.Level, id string) []statuslog.Entry {
	t.Helper()
	es, err := log.History(level, id, 0, 0)
	if err != nil {
		t.Fatalf("History(%s, %s): %v", level, id, err)
	}
	var out []statuslog.Entry
	for _, e := range es {
		if e.Type == statuslog.TypeStatus {
			out = append(out, e)
		}
	}
	return out
}

func TestAutomationStatusLogged(t *testing.T) {
	h, _ := newControlHarness(t, 4)
	log := openAutomationStatusLog(t)
	h.m.automations.SetStatusLog(log)

	a := h.diamond()
	paused, err := h.m.PauseAutomation(a.ID, "", a.Version)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.ResumeAutomation(a.ID, "", paused.Version); err != nil {
		t.Fatal(err)
	}

	got := statusEntries(t, log, statuslog.LevelAutomation, a.ID)
	want := [][2]string{{"draft", "active"}, {"active", "paused"}, {"paused", "active"}}
	if len(got) != len(want) {
		t.Fatalf("automation status entries: want %d, got %d: %+v", len(want), len(got), got)
	}
	for i, w := range want {
		if got[i].OldValue != w[0] || got[i].NewValue != w[1] {
			t.Fatalf("entry %d: want %s -> %s, got %q -> %q", i, w[0], w[1], got[i].OldValue, got[i].NewValue)
		}
	}
}

func historyOf(t *testing.T, log *statuslog.Log, level statuslog.Level, id string) []statuslog.Entry {
	t.Helper()
	es, err := log.History(level, id, 0, 0)
	if err != nil {
		t.Fatalf("History(%s, %s): %v", level, id, err)
	}
	return es
}

func countType(es []statuslog.Entry, typ statuslog.Type) int {
	n := 0
	for _, e := range es {
		if e.Type == typ {
			n++
		}
	}
	return n
}

func TestSameMemberIDKeepsHistoryPerAutomation(t *testing.T) {
	h, _ := newControlHarness(t, 4)
	log := openAutomationStatusLog(t)
	h.m.automations.SetStatusLog(log)
	mk := func(i int) *Automation {
		a, err := h.m.CreateAutomation(AutomationInput{Name: "p" + string(rune('a'+i)), EntryMemberID: "m0",
			Members: []AutomationMember{{ID: "m0", PRDID: h.prds[i].ID}}}, "operator")
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a1, a2 := mk(0), mk(1)
	if _, err := h.m.automations.Update(a1.ID, 0, func(a *Automation) error {
		a.Members[0].Status = MemberCompleted
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	key1, key2 := memberObjectID(a1.ID, "m0"), memberObjectID(a2.ID, "m0")
	if n := countType(historyOf(t, log, statuslog.LevelMember, key1), statuslog.TypeCreated); n != 1 {
		t.Fatalf("created entries for the first Automation's m0: want 1, got %d", n)
	}
	if n := countType(historyOf(t, log, statuslog.LevelMember, key2), statuslog.TypeCreated); n != 1 {
		t.Fatalf("created entries for the second Automation's m0: want 1, got %d", n)
	}
	last, ok, err := log.Last(statuslog.LevelMember, key2)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatalf("second Automation's m0 has a last value %q, want none: it was never changed", last.NewValue)
	}
	last, ok, err = log.Last(statuslog.LevelMember, key1)
	if err != nil || !ok || last.NewValue != string(MemberCompleted) {
		t.Fatalf("first Automation's m0 last value = %q ok=%v err=%v, want completed", last.NewValue, ok, err)
	}
}

func TestAutomationCreateRenameDeleteLogged(t *testing.T) {
	h, _ := newControlHarness(t, 4)
	log := openAutomationStatusLog(t)
	h.m.automations.SetStatusLog(log)

	a := h.diamond()
	if n := countType(historyOf(t, log, statuslog.LevelAutomation, a.ID), statuslog.TypeCreated); n != 1 {
		t.Fatalf("created entries for the Automation: want 1, got %d", n)
	}
	before := len(statusEntries(t, log, statuslog.LevelAutomation, a.ID))
	if _, err := h.m.automations.Update(a.ID, 0, func(x *Automation) error {
		x.Name = "renamed"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := len(statusEntries(t, log, statuslog.LevelAutomation, a.ID)); got != before {
		t.Fatalf("a rename without a status change wrote %d status entries, want none", got-before)
	}
	cancelForDelete(t, h, a.ID)
	if err := h.m.automations.Delete(a.ID); err != nil {
		t.Fatal(err)
	}
	if n := countType(historyOf(t, log, statuslog.LevelAutomation, a.ID), statuslog.TypeRemoved); n != 1 {
		t.Fatalf("removed entries for the Automation: want 1, got %d", n)
	}
}

func TestMemberStatusAndRemovalLogged(t *testing.T) {
	h, _ := newControlHarness(t, 4)
	log := openAutomationStatusLog(t)
	h.m.automations.SetStatusLog(log)

	a := h.diamond()
	key := memberObjectID(a.ID, "m1")
	if _, err := h.m.automations.Update(a.ID, 0, func(x *Automation) error {
		for i := range x.Members {
			if x.Members[i].ID == "m1" {
				x.Members[i].Status = MemberCompleted
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got := statusEntries(t, log, statuslog.LevelMember, key)
	if len(got) != 1 || got[0].NewValue != string(MemberCompleted) {
		t.Fatalf("status entries for m1: want one ending completed, got %+v", got)
	}

	cancelForDelete(t, h, a.ID)
	if err := h.m.automations.Delete(a.ID); err != nil {
		t.Fatal(err)
	}
	if n := countType(historyOf(t, log, statuslog.LevelMember, key), statuslog.TypeRemoved); n != 1 {
		t.Fatalf("removed entries for m1: want 1, got %d", n)
	}
}

func TestFailedSaveLeavesNoHistory(t *testing.T) {
	h, _ := newControlHarness(t, 4)
	log := openAutomationStatusLog(t)
	h.m.automations.SetStatusLog(log)

	a := h.diamond()
	count := func() int {
		return len(historyOf(t, log, statuslog.LevelAutomation, a.ID)) + len(historyOf(t, log, statuslog.LevelMember, memberObjectID(a.ID, "m1")))
	}
	before := count()

	path := filepath.Join(h.m.automations.dir, "automations.jsonl")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.automations.Update(a.ID, 0, func(x *Automation) error {
		x.Name = "unsaved"
		x.Members[1].Status = MemberCompleted
		return nil
	}); err == nil {
		t.Fatal("Update succeeded with the store file unwritable, want an error")
	}
	if after := count(); after != before {
		t.Fatalf("history grew from %d to %d on a failed save, want no entry", before, after)
	}
}

func cancelForDelete(t *testing.T, h *coordHarness, id string) {
	t.Helper()
	if _, err := h.m.automations.Update(id, 0, func(x *Automation) error {
		x.Status = AutomationCancelled
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
