package autonomous

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
)

func builtStory() []Story {
	return []Story{{Tasks: []Task{{ID: "t1", Title: "the code", Status: TaskCompleted}}}}
}

// Source: status plan row "built value listed as merge pending"; definitions, "Merge pending".
func TestNewStatusListedAsMergePending(t *testing.T) {
	th, _ := newMergePendingHarness(t, config.MergePendingModeOn, 10)
	th.setStatus(t, 0, PRDBuiltAwaitingProof)
	p, _ := th.h.m.store.GetPRD(th.h.prds[0].ID)
	p.Story = builtStory()
	if err := th.h.m.store.SavePRD(p); err != nil {
		t.Fatal(err)
	}
	check := func() (string, bool) {
		prd, _ := th.h.m.store.GetPRD(th.h.prds[0].ID)
		title, _, alert := th.h.c.mergePendingCheck(prd, config.MergePendingModeOn, "/repos/base", th.clock, 10*time.Minute)
		return title, alert
	}

	if !mergePendingCovers(PRDBuiltAwaitingProof, false) {
		t.Fatal("built work is not covered without merge_pending_include_terminal")
	}
	check()
	rec := th.record(t, 0)
	if rec == nil || rec.Status != TriageStatusMergePending || rec.Branch != mergeTestBranch {
		t.Fatalf("record = %+v, want merge_pending on %s", rec, mergeTestBranch)
	}
	th.advance(10 * time.Minute)
	title, alert := check()
	if !alert || !strings.Contains(title, string(PRDBuiltAwaitingProof)) {
		t.Fatalf("alert = %v %q, want one naming %s", alert, title, PRDBuiltAwaitingProof)
	}

	th.h.m.coordinator = th.h.c // as after Coordinator.Start
	st := th.h.m.MergeStatus()
	if len(st.Automata) != 1 {
		t.Fatalf("merge status = %+v, want the built Automaton", st.Automata)
	}
	if e := st.Automata[0]; e.State != MergeStatePending || e.PendingSince == nil || e.AlertedAt == nil {
		t.Fatalf("merge status entry = %+v, want pending with its times", e)
	}

	prd, _ := th.h.m.store.GetPRD(th.h.prds[0].ID)
	watch := NewSupervisorWatchWork(&fakeSupervisorWatchPRDLister{prds: []*PRD{prd}}, nil, nil)
	if got := watch.CheckAutomatonNotMerged(); len(got) != 1 {
		t.Fatalf("automaton_not_merged findings = %+v, want 1", got)
	}

	base := amgBaseRepo(t)
	amgBranchAhead(t, base)
	m, ahead := amgRig(t, base, PRDBuiltAwaitingProof)
	if got := m.AutomatonMergeState(ahead); got != MergeStateFinishedNotMerged {
		t.Fatalf("merge state = %q, want %q", got, MergeStateFinishedNotMerged)
	}
}

// Source: status plan row "built value selectable, every bar unchanged".
func TestSelectionAcceptsNewStatus(t *testing.T) {
	record := func(s PRDStatus) *PRD {
		return &PRD{ID: "a1", Status: s, Story: builtStory()}
	}
	if got := mergeBarred(record(PRDBuiltAwaitingProof)); len(got) != 0 {
		t.Fatalf("built work is barred: %v", got)
	}
	bars := map[string]func(p *PRD){
		"template":    func(p *PRD) { p.IsTemplate = true },
		"hold":        func(p *PRD) { p.Hold = &HoldState{Reason: "wait"} },
		"uncommitted": func(p *PRD) { p.UncommittedWork = &UncommittedWorkHold{} },
		"shipped":     func(p *PRD) { p.MergeCommit, p.MergedInRelease = "abc", "9.0.0" },
		"kept":        func(p *PRD) { p.Landing = &Landing{State: LandingKept, Reason: "later"} },
		"dropped":     func(p *PRD) { p.ClosedOutcome = OutcomeDropped },
		"open code":   func(p *PRD) { p.Story[0].Tasks = append(p.Story[0].Tasks, Task{ID: "t2", Title: "more"}) },
		"no work":     func(p *PRD) { p.Story = nil },
	}
	for name, bar := range bars {
		built, completed := record(PRDBuiltAwaitingProof), record(PRDCompleted)
		bar(built)
		bar(completed)
		got, want := mergeBarred(built), mergeBarred(completed)
		if len(want) == 0 || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: built barred %v, completed barred %v", name, got, want)
		}
	}
}

// Source: status plan row "digest shows it; treated as run ended".
func TestPassesTreatNewStatusAsEnded(t *testing.T) {
	th := newTriageHarness(t, 1, 10)
	th.setStatus(t, 0, PRDBuiltAwaitingProof)
	id := th.h.prds[0].ID

	if done, status := th.h.c.dependencyUpdateFinished(id); !done || status != string(PRDBuiltAwaitingProof) {
		t.Errorf("dependency update run: finished=%v status=%q", done, status)
	}
	if !prdFinishedForPairing(PRDBuiltAwaitingProof) {
		t.Error("pairing warnings still count built work as work to plan")
	}
	p := &PRD{ID: "a1", Status: PRDBuiltAwaitingProof, Story: builtStory()}
	if cause, _, ok := finishedWorkCause(p); !ok || cause != FinishedWorkNotMerged {
		t.Errorf("finished work cause = %q %v, want %q", cause, ok, FinishedWorkNotMerged)
	}
	if _, err := th.h.m.Archive(id, "operator"); err == nil {
		t.Error("built work was archived")
	}

	base := amgBaseRepo(t)
	m, gone := amgRig(t, base, PRDBuiltAwaitingProof)
	gone.Story = builtStory()
	if err := m.store.SavePRD(gone); err != nil {
		t.Fatal(err)
	}
	item, ok := m.auditRecord(t.Context(), NewMergeGitRunner(), base, gone, time.Now())
	if !ok || item.Cause != FinishedWorkBranchGone {
		t.Errorf("built work whose branch is gone: %+v %v, want %q", item, ok, FinishedWorkBranchGone)
	}
}
