package autonomous

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/statuslog"
)

// docs/datawatch-definitions.md, Priority: a priority orders ready work and never puts it ahead of what it is sequenced after.
func TestPriorityNeverPutsWorkAheadOfItsDependency(t *testing.T) {
	h := newLaneFillHarness(t, "shadow")
	base := h.addPRD("base work", PRDApproved, "gpu", "pi-prompt")
	next := h.addPRD("later work", PRDApproved, "gpu", "pi-prompt")
	next.Spec = "sequenced after " + base.ID
	if err := h.m.store.SavePRD(next); err != nil {
		t.Fatal(err)
	}
	lg, err := statuslog.Open(filepath.Join(t.TempDir(), "status-history.log"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lg.Close() })
	h.m.Store().SetStatusLog(lg)
	if err := h.m.SetPRDPriority(next.ID, 99, "session:dep-test"); err != nil {
		t.Fatal(err)
	}
	if err := h.m.SetPRDPriority(base.ID, 0, "operator"); err != nil {
		t.Fatal(err)
	}
	es, err := lg.History(statuslog.LevelAutomaton, next.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var orders []statuslog.Entry
	for _, e := range es {
		if e.Type == statuslog.TypeOrder {
			orders = append(orders, e)
		}
	}
	if len(orders) != 1 || orders[0].Actor != "session:dep-test" {
		t.Fatalf("order entries of the later work = %+v, want one by session:dep-test", orders)
	}

	in, _ := h.c.laneFillSnapshot(context.Background(), h.m.Config().LaneFill, h.now)
	var started []string
	for _, d := range PlanLaneFill(in) {
		if d.Action == LaneFillActionStartPRD {
			started = append(started, d.PRDID)
		}
	}
	if len(started) == 0 || started[0] != base.ID {
		t.Fatalf("first start = %v, want the base work %s first", started, base.ID)
	}
	for _, id := range started {
		if id == next.ID {
			t.Fatalf("priority 99 started %s while %s has not landed", next.ID, base.ID)
		}
	}
	for _, c := range in.Candidates {
		if c.ID == next.ID && c.HoldCode != LaneFillReasonSequencedAfterUnshipped {
			t.Errorf("hold code of the later work = %q, want %q", c.HoldCode, LaneFillReasonSequencedAfterUnshipped)
		}
	}
}

// docs/datawatch-definitions.md, Priority: every priority change is one order entry in the status history.
func TestPriorityChangeLogged(t *testing.T) {
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	lg, err := statuslog.Open(filepath.Join(t.TempDir(), "status-history.log"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lg.Close() })
	m.Store().SetStatusLog(lg)
	p, err := m.CreatePRD("spec", t.TempDir(), "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	orders := func() []statuslog.Entry {
		t.Helper()
		es, err := lg.History(statuslog.LevelAutomaton, p.ID, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		var out []statuslog.Entry
		for _, e := range es {
			if e.Type == statuslog.TypeOrder {
				out = append(out, e)
			}
		}
		return out
	}
	detail := func(e statuslog.Entry) (int, int, string) {
		t.Helper()
		var d struct {
			List string `json:"list"`
			Old  int    `json:"old"`
			New  int    `json:"new"`
		}
		if err := json.Unmarshal(e.Detail, &d); err != nil {
			t.Fatalf("detail %q: %v", e.Detail, err)
		}
		return d.Old, d.New, d.List
	}

	for _, n := range []int{50, 0} {
		if err := m.SetPRDPriority(p.ID, n, "session:log-test"); err != nil {
			t.Fatal(err)
		}
	}
	got := orders()
	if len(got) != 2 {
		t.Fatalf("%d order entries after two changes, want 2", len(got))
	}
	for i, want := range [][2]int{{0, 50}, {50, 0}} {
		old, now, list := detail(got[i])
		if old != want[0] || now != want[1] || list != "priority" {
			t.Errorf("entry %d: list %q old %d new %d, want priority %d -> %d", i, list, old, now, want[0], want[1])
		}
		if got[i].Actor != "session:log-test" || got[i].ObjectID != p.ID {
			t.Errorf("entry %d: actor %q object %q, want session:log-test and %s", i, got[i].Actor, got[i].ObjectID, p.ID)
		}
	}

	if err := m.SetPRDPriority(p.ID, 0, "operator"); err != nil {
		t.Fatal(err)
	}
	if n := len(orders()); n != 2 {
		t.Errorf("setting the same number again made %d entries, want still 2", n)
	}
	if err := m.SetPRDPriority("no-such-automaton", 5, "operator"); err == nil {
		t.Error("unknown Automaton accepted")
	}
	if n := len(orders()); n != 2 {
		t.Errorf("a refused change made %d entries, want still 2", n)
	}
}

// internal/autonomous/api.go (SetPRDPriority): the API wrapper hands the caller to the order entry, it is not where the name is invented.
func TestPriorityChangeActorComesThroughTheAPI(t *testing.T) {
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	lg, err := statuslog.Open(filepath.Join(t.TempDir(), "status-history.log"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lg.Close() })
	m.Store().SetStatusLog(lg)
	p, err := m.CreatePRD("spec", t.TempDir(), "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	a := &API{M: m}
	if _, err := a.SetPRDPriority(p.ID, 5, "session:api-test"); err != nil {
		t.Fatal(err)
	}
	es, err := lg.History(statuslog.LevelAutomaton, p.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var orders []statuslog.Entry
	for _, e := range es {
		if e.Type == statuslog.TypeOrder {
			orders = append(orders, e)
		}
	}
	if len(orders) != 1 || orders[0].Actor != "session:api-test" {
		t.Fatalf("order entries = %+v, want one by session:api-test", orders)
	}
}
