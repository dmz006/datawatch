package session

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/inference"
)

// refuseAll is the daemon's check over a registry where nothing may do tasks.
func refuseAll(t *testing.T) StartUseCheck {
	t.Helper()
	reg := inference.NewRegistry()
	if err := reg.Add(&inference.LLM{Name: "claude-code", Kind: inference.KindClaudeCode, Uses: []string{"check"}}); err != nil {
		t.Fatal(err)
	}
	return func(chosen, launches, use string) error {
		return inference.CheckStartUse(reg, chosen, launches, inference.Use(use))
	}
}

func useCheckManager(t *testing.T) (*Manager, *ScheduleStore) {
	t.Helper()
	m, err := NewManager("testhost", t.TempDir(), "echo", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	allowTestTemp(m)
	m.WithFakeTmux()
	t.Cleanup(func() { _ = m.Close() })
	t.Cleanup(m.WaitBackground)
	store, err := NewScheduleStore(t.TempDir() + "/schedule.json")
	if err != nil {
		t.Fatal(err)
	}
	m.SetScheduleStore(store)
	m.SetUseCheck(refuseAll(t))
	return m, store
}

// A scheduled session start on a blocked entry starts nothing, stops the
// schedule with the reason and alerts once; no re-arm mode retries it.
func TestScheduledStart_BlockedUseStopsTheSchedule(t *testing.T) {
	for _, mode := range []string{"", RearmNextFire, RearmBackoff} {
		m, store := useCheckManager(t)
		m.SetScheduleRearmPolicy(func() RearmPolicy { return RearmPolicy{Mode: mode} })
		var alerts []ScheduleAlert
		m.SetScheduleAlertHook(func(a ScheduleAlert) { alerts = append(alerts, a) })
		now := time.Now()
		cron, err := store.AddSpawn(AddSpawnOptions{Task: "x", CronExpr: "* * * * *", RunAt: now, ProjectDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		once, err := store.AddDeferredSession("later", "y", t.TempDir(), "", now)
		if err != nil {
			t.Fatal(err)
		}
		m.FireDueSessions(context.Background(), now.Add(time.Second))
		m.FireDueSessions(context.Background(), now.Add(48*time.Hour))
		if n := len(m.ListSessions()); n != 0 {
			t.Fatalf("mode %q: %d sessions started on a blocked entry", mode, n)
		}
		for _, id := range []string{cron.ID, once.ID} {
			got, _ := store.Get(id)
			if got.State != SchedFailed || got.RearmState != RearmStateGaveUp || len(got.FireHistory) != 1 ||
				!strings.Contains(got.LastError, "model use refused: ") {
				t.Fatalf("mode %q: schedule %s: state=%s rearm=%s tries=%d error=%q", mode, id, got.State, got.RearmState, len(got.FireHistory), got.LastError)
			}
		}
		if len(alerts) != 2 || !strings.Contains(alerts[0].Err.Error(), "model use refused: ") {
			t.Fatalf("mode %q: alerts=%+v", mode, alerts)
		}
	}
}

// A script schedule runs a command and no model, so no list applies to it.
func TestScheduledStart_SubprocessNeedsNoUse(t *testing.T) {
	m, store := useCheckManager(t)
	now := time.Now()
	sc, err := store.AddSpawn(AddSpawnOptions{Task: "true", Subprocess: true, RunAt: now, ProjectDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	m.FireDueSessions(context.Background(), now.Add(time.Second))
	got, _ := store.Get(sc.ID)
	list := m.ListSessions()
	if len(list) != 1 || got.LastFireResult != "spawned" || list[0].ModelUse != "" {
		t.Fatalf("sessions=%d result=%q error=%q", len(list), got.LastFireResult, got.LastError)
	}
	// The command runs in the background and writes to the data folder until it
	// ends; wait for that before the test's folders are removed.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if s, ok := m.GetSession(list[0].FullID); ok && (s.State == StateComplete || s.State == StateFailed) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the scheduled command never ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A start that sets no RequireUse is the operator's and is never asked.
func TestStart_OperatorStartNotChecked(t *testing.T) {
	m, _ := useCheckManager(t)
	asked := false
	m.SetUseCheck(func(string, string, string) error { asked = true; return nil })
	if err := m.CheckRequiredUse(&StartOptions{Backend: "opencode"}); err != nil || asked {
		t.Fatalf("operator start was checked: asked=%v err=%v", asked, err)
	}
}
