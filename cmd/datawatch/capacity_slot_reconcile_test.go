package main

import (
	"reflect"
	"strings"
	"testing"
	"time"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/capacity"
)

type fakeSlotLedger struct{ leases []capacity.Lease }

func (f *fakeSlotLedger) Leases() []capacity.Lease { return append([]capacity.Lease(nil), f.leases...) }
func (f *fakeSlotLedger) ReleaseIf(holder string, acquired time.Time) bool {
	for i, l := range f.leases {
		if l.Holder == holder && l.Acquired.Equal(acquired) {
			f.leases = append(f.leases[:i], f.leases[i+1:]...)
			return true
		}
	}
	return false
}

func TestSlotReconcileFreesOrphanAndKeepsLiveSession(t *testing.T) {
	old := time.Now().Add(-time.Hour)
	led := &fakeSlotLedger{leases: []capacity.Lease{
		{Holder: "judge:orphan1", Pools: []string{autonomous.PiPromptPool}, Acquired: old},
		{Holder: "verify:live1", Pools: []string{autonomous.PiPromptPool}, Acquired: old, SessionID: "s-live"},
	}}
	var alerts, logs []string
	counted := 0
	freed := runSlotReconcile(slotReconcileDeps{
		Ledger:     led,
		Sessions:   sessionLiveFn(func(id string) bool { return id == "s-live" }),
		Nodes:      ledgerNodeLease{now: time.Now, grace: time.Minute},
		Done:       automatonFinishedFn(func(string) bool { return false }),
		HolderName: func(h string) string { return "Judging rules: Ship the widget (orphan1)" },
		Alert: func(n alertspkg.Notice) {
			title, body := n.Text()
			if n.Code() != "capacity_slot_freed_pi_prompt" || n.Level() != alertspkg.LevelWarn ||
				!reflect.DeepEqual(n.Args(), []string{"Judging rules: Ship the widget (orphan1)", autonomous.SlotReasonNoSessionNoLease}) {
				t.Errorf("notice = code %q level %q args %q, want capacity_slot_freed_pi_prompt warn with the holder and the reason", n.Code(), n.Level(), n.Args())
			}
			alerts = append(alerts, title+": "+body)
		},
		Logf:  func(f string, a ...any) { logs = append(logs, f) },
		Count: func() { counted++ },
	})
	if len(freed) != 1 || freed[0].Holder != "judge:orphan1" {
		t.Fatalf("freed = %+v, want only the orphan", freed)
	}
	if len(led.leases) != 1 || led.leases[0].Holder != "verify:live1" {
		t.Fatalf("live-session slot must remain, got %+v", led.leases)
	}
	if len(alerts) != 1 || len(logs) != 1 || counted != 1 {
		t.Fatalf("alerts=%d logs=%d counted=%d, want 1 each", len(alerts), len(logs), counted)
	}
	for _, want := range []string{"Ship the widget", "orphan1", autonomous.PiPromptPool, autonomous.SlotReasonNoSessionNoLease} {
		if !strings.Contains(alerts[0], want) {
			t.Errorf("alert %q missing %q", alerts[0], want)
		}
	}
	if again := runSlotReconcile(slotReconcileDeps{Ledger: led, Sessions: sessionLiveFn(func(id string) bool { return id == "s-live" }), Nodes: ledgerNodeLease{now: time.Now, grace: time.Minute}}); len(again) != 0 {
		t.Fatalf("second pass freed %+v", again)
	}
}

func TestSlotReconcileGraceFromSetting(t *testing.T) {
	now := time.Now()
	grace := 30 * time.Second
	n := ledgerNodeLease{now: func() time.Time { return now }, grace: grace}
	young := capacity.Lease{Holder: "h1", Pools: []string{"llm:pi-prompt"}, Acquired: now.Add(-grace / 2)}
	old := capacity.Lease{Holder: "h2", Pools: []string{"llm:pi-prompt"}, Acquired: now.Add(-2 * grace)}
	if !n.HasNodeLease(young) {
		t.Error("a lease younger than the grace must keep its node lease")
	}
	if n.HasNodeLease(old) {
		t.Error("a lease older than the grace with no node pool must not have a node lease")
	}
	n.grace = 3 * time.Minute
	if !n.HasNodeLease(old) {
		t.Error("a longer grace must cover the older lease")
	}
}
