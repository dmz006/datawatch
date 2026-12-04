package autonomous

import (
	"encoding/json"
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

	es, err := log.History(statuslog.LevelMember, memberObjectID(a.ID, "m1"), 0, 0)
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
	es, err := log.History(statuslog.LevelMember, memberObjectID(a.ID, "m0"), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var created int
	for _, e := range es {
		if e.Type == statuslog.TypeCreated && e.ObjectID == memberObjectID(a.ID, "m0") {
			created++
		}
	}
	if created != 1 || a.ID == "" {
		t.Fatalf("created entries for m0: want 1, got %d", created)
	}
}

func TestEdgeChangesLoggedPerOutcome(t *testing.T) {
	h, _ := newControlHarness(t, 4)
	log := openAutomationStatusLog(t)
	h.m.automations.SetStatusLog(log)

	a := h.diamond()
	if _, err := h.m.automations.Update(a.ID, 0, func(x *Automation) error {
		for i := range x.Members {
			if x.Members[i].ID == "m1" {
				x.Members[i].OnBlocked = "m3"
				x.Members[i].OnFailed = "m2"
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var paths []statuslog.Entry
	for _, e := range historyOf(t, log, statuslog.LevelMember, memberObjectID(a.ID, "m1")) {
		if e.Type == statuslog.TypePath {
			paths = append(paths, e)
		}
	}
	if len(paths) != 1 {
		t.Fatalf("path entries for m1: want 1, got %d", len(paths))
	}
	var detail map[string][2]string
	if err := json.Unmarshal(paths[0].Detail, &detail); err != nil {
		t.Fatalf("path detail is not JSON: %v", err)
	}
	if detail["on_blocked"][1] != "m3" || detail["on_failed"][1] != "m2" {
		t.Fatalf("path detail %v, want on_blocked to m3 and on_failed to m2", detail)
	}
}

func TestForkJoinAndEntryChangesLogPaths(t *testing.T) {
	build := func(entry string, forkBranches, joinBranches []string) *Automation {
		return &Automation{ID: "a1", Name: "a", Status: AutomationActive, EntryMemberID: entry, Members: []AutomationMember{
			{ID: "f1", Kind: MemberKindFork, ForkMembers: forkBranches},
			{ID: "j1", Kind: MemberKindJoin, JoinMembers: joinBranches},
		}}
	}
	old := build("f1", []string{"b1", "b2"}, []string{"b1", "b2"})
	cur := build("j1", []string{"b1", "b3"}, []string{"b1", "b2", "b3"})
	entries := automationStatusEntries(old, cur)

	var autoPath, forkPath, joinPath []statuslog.Entry
	for _, e := range entries {
		if e.Type != statuslog.TypePath {
			continue
		}
		switch e.ObjectID {
		case "a1":
			autoPath = append(autoPath, e)
		case memberObjectID("a1", "f1"):
			forkPath = append(forkPath, e)
		case memberObjectID("a1", "j1"):
			joinPath = append(joinPath, e)
		}
	}
	if len(autoPath) != 1 || len(forkPath) != 1 || len(joinPath) != 1 {
		t.Fatalf("path entries: automation %d, fork %d, join %d; want 1 each", len(autoPath), len(forkPath), len(joinPath))
	}
	var entryDetail struct {
		EntryMemberID [2]string `json:"entry_member_id"`
	}
	if err := json.Unmarshal(autoPath[0].Detail, &entryDetail); err != nil || entryDetail.EntryMemberID != [2]string{"f1", "j1"} {
		t.Fatalf("entry change detail %s (%v), want entry_member_id f1 to j1", autoPath[0].Detail, err)
	}
	var forkDetail struct {
		ForkMembers [2][]string `json:"fork_members"`
	}
	if err := json.Unmarshal(forkPath[0].Detail, &forkDetail); err != nil || forkDetail.ForkMembers[1][1] != "b3" {
		t.Fatalf("fork change detail %s (%v), want fork_members to end with b3", forkPath[0].Detail, err)
	}
	var joinDetail struct {
		JoinMembers [2][]string `json:"join_members"`
	}
	if err := json.Unmarshal(joinPath[0].Detail, &joinDetail); err != nil || len(joinDetail.JoinMembers[1]) != 3 {
		t.Fatalf("join change detail %s (%v), want join_members of three", joinPath[0].Detail, err)
	}
}
