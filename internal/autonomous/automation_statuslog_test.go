package autonomous

import (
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
