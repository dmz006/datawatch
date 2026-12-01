package autonomous

import (
	"testing"

	"github.com/dmz006/datawatch/internal/statuslog"
)

func TestRewireLogged(t *testing.T) {
	h, _ := newControlHarness(t, 4)
	log := openAutomationStatusLog(t)
	h.m.automations.SetStatusLog(log)

	a := h.diamond()
	if _, err := h.m.ReorderEdges(a.ID, "m1", "m3", "m2", "", "frank", a.Version); err != nil {
		t.Fatal(err)
	}

	es, err := log.History(statuslog.LevelMember, "m1", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var rewired []statuslog.Entry
	for _, e := range es {
		if e.Type == statuslog.TypePath {
			rewired = append(rewired, e)
		}
	}
	if len(rewired) != 1 {
		t.Fatalf("rewire entries for m1: want 1, got %d: %+v", len(rewired), es)
	}
	if rewired[0].Parents[0].ID != a.ID {
		t.Fatalf("rewire entry parent: want %s, got %+v", a.ID, rewired[0].Parents)
	}
}

func TestMemberCreateLogged(t *testing.T) {
	h, _ := newControlHarness(t, 4)
	log := openAutomationStatusLog(t)
	h.m.automations.SetStatusLog(log)

	a := h.diamond()
	es, err := log.History(statuslog.LevelMember, "m0", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var created int
	for _, e := range es {
		if e.Type == statuslog.TypeCreated && e.ObjectID == "m0" {
			created++
		}
	}
	if created != 1 || a.ID == "" {
		t.Fatalf("created entries for m0: want 1, got %d", created)
	}
}
