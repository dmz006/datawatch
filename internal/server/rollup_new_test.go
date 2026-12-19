package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
)

type builtArcFake struct {
	fakeOrchAutonomous
	prds  []*autonomous.PRD
	autos []any
}

func (f *builtArcFake) ListAutomations() []any { return f.autos }

func (f *builtArcFake) ListPRDs() []any {
	out := make([]any, len(f.prds))
	for i, p := range f.prds {
		out[i] = p
	}
	return out
}

func (f *builtArcFake) GetPRD(id string) (any, bool) {
	for _, p := range f.prds {
		if p.ID == id {
			return p, true
		}
	}
	return nil, false
}

func asJSONMap(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Source: status plan row "counted apart"; built work is not done until it lands.
func TestProjectRollupNewStatus(t *testing.T) {
	built := historyPRD("built1", autonomous.PRDBuiltAwaitingProof, historyNow.Add(-time.Hour))
	built.Git.Branch = "automaton/built1"
	done := historyPRD("done1", autonomous.PRDCompleted, historyNow.Add(-time.Hour))
	entries := summaryOf([]*autonomous.PRD{built, done})

	out := buildProjectRollup(rollupInput{Project: "acme", Dir: "/srv/acme", Entries: entries,
		WindowDays: 7, Now: historyNow, ShippedEnabled: true})
	for name, g := range map[string]rollupGroup{"unassigned": out.Unassigned, "total": out.Total} {
		if g.Throughput.AutomataFinished != 1 {
			t.Errorf("%s: automata finished = %d, want the completed one only", name, g.Throughput.AutomataFinished)
		}
		if got := asJSONMap(t, g)["built_awaiting_proof"]; got != float64(1) {
			t.Errorf("%s: built_awaiting_proof = %v, want 1", name, got)
		}
	}
	for _, a := range out.Total.Automata {
		if a.ID == built.ID && (a.Finished || a.Status != string(autonomous.PRDBuiltAwaitingProof)) {
			t.Errorf("built line = %+v", a)
		}
	}
	if !rollupMergeSensitive(summaryOf([]*autonomous.PRD{built})) {
		t.Error("a built branch can land with no record write, so the cached roll-up must expire")
	}

	e := &summaryOf([]*autonomous.PRD{built})[0]
	if got := timelineAutomatonStatus(e); got != tlStatusWaiting {
		t.Errorf("timeline status = %q, want %q", got, tlStatusWaiting)
	}
	if sp := timelineAutomatonSpan(e); sp.running || sp.last == nil {
		t.Errorf("timeline span of built work with no timed task = %+v, want ended", sp)
	}
	both := summaryOf([]*autonomous.PRD{built, done})
	if got := timelineArcStatus("", []*autonomous.SummaryEntry{&both[0], &both[1]}); got == tlStatusCompleted {
		t.Error("a plan with built work reads completed")
	}

	s := &Server{autonomousMgr: &builtArcFake{prds: []*autonomous.PRD{built}, autos: []any{
		&autonomous.Automation{ID: "au1", Members: []autonomous.AutomationMember{
			{PRDID: built.ID, Stage: "features", Status: autonomous.MemberRunning},
			{PRDID: built.ID, Stage: "bugs", Status: autonomous.MemberCompleted},
		}},
	}}}
	view := arcBuilder{Arcs: serverArcSource{s}}.buildArc("au1")
	for _, st := range view.Stages {
		if st.Total == 0 {
			continue
		}
		m := asJSONMap(t, st)
		if st.Done != 0 || st.Running != 0 || m["built_awaiting_proof"] != float64(1) {
			t.Errorf("dashboard stage = %v, want built counted apart", m)
		}
	}
	prds := asJSONMap(t, s.shippedCardData())["prds"].(map[string]any)
	if prds["completed"] != nil || prds[string(autonomous.PRDBuiltAwaitingProof)] != float64(1) {
		t.Errorf("shipped card = %v", prds)
	}

	live := historyPRD("live1", autonomous.PRDRunning, historyNow.Add(-time.Hour))
	s = &Server{autonomousMgr: &builtArcFake{prds: []*autonomous.PRD{built, live}, autos: []any{
		&autonomous.Automation{ID: "au2", Members: []autonomous.AutomationMember{
			{PRDID: built.ID, Stage: "maintenance", Status: autonomous.MemberPending},
			{PRDID: built.ID, Stage: "features", Status: autonomous.MemberSkipped},
			{PRDID: live.ID, Stage: "bugs", Status: autonomous.MemberCompleted},
		}},
	}}}
	view = arcBuilder{Arcs: serverArcSource{s}}.buildArc("au2")
	if got := asJSONMap(t, view.MaintenanceQueue); got["built_awaiting_proof"] != float64(1) {
		t.Errorf("maintenance lane = %v, want the pending built member counted apart", got)
	}
	for _, st := range view.Stages {
		if st.Total == 1 && (st.Done != 1 || st.BuiltAwaitingProof != 0) {
			t.Errorf("stage = %+v, want a skipped member and unbuilt work to keep their own status", st)
		}
	}

	// Reopened after it shipped: the old merge commit does not prove the rebuilt work.
	again := historyPRD("again1", autonomous.PRDBuiltAwaitingProof, historyNow.Add(-time.Hour))
	again.MergeCommit = "abc1234"
	again.ClosedWorkOverride = &autonomous.ClosedWorkOverride{Commit: "abc1234"}
	reopened := summaryOf([]*autonomous.PRD{again})
	total := buildProjectRollup(rollupInput{Project: "acme", Dir: "/srv/acme", Entries: reopened,
		WindowDays: 7, Now: historyNow, ShippedEnabled: true}).Total
	if total.Throughput.AutomataFinished != 0 || total.BuiltAwaitingProof != 1 || total.Automata[0].Finished {
		t.Errorf("reopened: finished = %d, built = %d, line = %+v", total.Throughput.AutomataFinished,
			total.BuiltAwaitingProof, total.Automata[0])
	}
	if got := timelineAutomatonStatus(&reopened[0]); got != tlStatusWaiting {
		t.Errorf("reopened: timeline status = %q, want %q", got, tlStatusWaiting)
	}
	if got := timelineArcStatus("", []*autonomous.SummaryEntry{&reopened[0]}); got == tlStatusCompleted {
		t.Error("reopened: a plan with rebuilt work reads completed")
	}
}

// Source: status plan row "not in history as done".
func TestProjectHistoryNewStatus(t *testing.T) {
	built := historyPRD("built1", autonomous.PRDBuiltAwaitingProof, historyNow.Add(-time.Hour))
	done := historyPRD("done1", autonomous.PRDCompleted, historyNow.Add(-2*time.Hour))
	prds := []*autonomous.PRD{built, done}
	out := buildProjectHistory(historyInput{Project: "acme", Dir: "/srv/acme",
		Entries: summaryOf(prds), Load: loaderOf(prds), Limit: 50, Now: historyNow})
	if out.Total != 1 || out.Items[0].ID != done.ID {
		t.Errorf("history = %+v, want the completed Automaton only", out.Items)
	}
	for _, r := range out.Gantt {
		if r.AutomatonID == built.ID {
			t.Errorf("built work has a history bar: %+v", r)
		}
	}
}

// Source: status plan row "filter and bucket".
func TestListFilterAcceptsNewStatus(t *testing.T) {
	prds := prdListFixture(2) // completed, running
	prds[1].Status = autonomous.PRDBuiltAwaitingProof
	prds[1].UpdatedAt = prdListBase.Add(-time.Hour)
	s := &Server{autonomousMgr: &prdListFake{prds: prds}}

	ids := func(query string) []string {
		rows, _ := prdListDecode(t, prdListGet(t, s, query))
		var out []string
		for _, r := range rows {
			out = append(out, r["id"].(string))
		}
		return out
	}
	if got := ids("?status=built_awaiting_proof"); len(got) != 1 || got[0] != prds[1].ID {
		t.Errorf("status=built_awaiting_proof rows = %v", got)
	}
	if got := ids("?status=completed"); len(got) != 1 || got[0] != prds[0].ID {
		t.Errorf("status=completed rows = %v", got)
	}
	if got := ids("?active=1"); len(got) != 1 || got[0] != prds[1].ID {
		t.Errorf("active rows = %v, want the built Automaton", got)
	}
	if got := ids("?limit=1"); len(got) != 2 {
		t.Errorf("first unfiltered page = %v, want built work kept on it with other active work", got)
	}
}
