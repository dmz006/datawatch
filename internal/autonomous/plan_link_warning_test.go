package autonomous

// Behaviour under test: docs/howto/plan-records.md, "The warning for an Automaton with no plan".

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type planLinkRecord struct {
	project, body, automaton string
	state                    PlanLinkFindingState
}

// planLinkRig stands in for the plan records and the alert store.
type planLinkRig struct {
	t          *testing.T
	m          *Manager
	dir, repo  string
	findings   map[string]*planLinkRecord
	linked     map[string]bool
	alerts     []string
	markerSeen []bool
	off        bool
	failCreate bool
	failAttach bool
}

func newPlanLinkRig(t *testing.T) *planLinkRig {
	t.Helper()
	r := &planLinkRig{t: t, dir: t.TempDir(), repo: t.TempDir(),
		findings: map[string]*planLinkRecord{}, linked: map[string]bool{}}
	r.m = r.open()
	return r
}

// open is a manager over the rig's folder, not yet wired to the warning.
func (r *planLinkRig) open() *Manager {
	r.t.Helper()
	m, err := NewManager(r.dir, DefaultConfig(), nil)
	if err != nil {
		r.t.Fatal(err)
	}
	m.SetProjectLinkProjectsFn(func() map[string]ProjectLinkProject {
		return map[string]ProjectLinkProject{"proj": {Dir: r.repo}}
	})
	return m
}

func (r *planLinkRig) wire() {
	r.m.SetAlertSink(func(level, title, body string) string {
		r.alerts = append(r.alerts, level+"|"+title+"|"+body)
		r.markerSeen = append(r.markerSeen, r.marker())
		return "a"
	})
	r.m.SetPlanLinkWarning(PlanLinkWarningHooks{
		Enabled: func() bool { return !r.off },
		Linked:  func(id string) bool { return r.linked[id] },
		Find: func(title string) (PlanLinkFinding, bool, error) {
			f, ok := r.findings[title]
			if !ok {
				return PlanLinkFinding{}, false, nil
			}
			return PlanLinkFinding{Ref: title, State: f.state, Attached: f.automaton != ""}, true, nil
		},
		Create: func(project, title, body string) (string, error) {
			if r.failCreate {
				return "", errors.New("disk full")
			}
			if _, dup := r.findings[title]; dup {
				r.t.Errorf("finding created twice: %s", title)
			}
			r.findings[title] = &planLinkRecord{project: project, body: body}
			return title, nil
		},
		Attach: func(ref, id string) error {
			if r.failAttach {
				return errors.New("disk full")
			}
			r.findings[ref].automaton = id
			return nil
		},
		SetFixed: func(ref string, fixed bool) error {
			r.findings[ref].state = PlanLinkFindingOpen
			if fixed {
				r.findings[ref].state = PlanLinkFindingFixed
			}
			return nil
		},
	})
}

func (r *planLinkRig) create() string {
	r.t.Helper()
	p, err := r.m.CreatePRD("build the thing\nmore detail", r.repo, "", "", EffortNormal)
	if err != nil {
		r.t.Fatal(err)
	}
	return p.ID
}

func (r *planLinkRig) pass() {
	r.t.Helper()
	if err := r.m.CheckPlanLinks(); err != nil {
		r.t.Fatal(err)
	}
}

func (r *planLinkRig) marker() bool {
	_, err := os.Stat(filepath.Join(r.m.store.dir, "plan_link_warning.done"))
	return err == nil
}

func (r *planLinkRig) finding(id string) *planLinkRecord {
	return r.findings["Automaton "+id+" is not linked to a plan"]
}

func (r *planLinkRig) wantFinding(id string, state PlanLinkFindingState) {
	r.t.Helper()
	f := r.finding(id)
	if f == nil {
		r.t.Fatalf("no finding for %s: %v", id, r.findings)
	}
	if f.state != state || f.automaton != id || f.project != "proj" {
		r.t.Fatalf("finding of %s = %+v, want state %v attached in proj", id, *f, state)
	}
}

func (r *planLinkRig) wantCounts(findings, alerts int) {
	r.t.Helper()
	if len(r.findings) != findings || len(r.alerts) != alerts {
		r.t.Fatalf("findings = %d, want %d; alerts = %q, want %d", len(r.findings), findings, r.alerts, alerts)
	}
}

func TestPlanLinkWarningCreationGivesOneFindingAndOneAlert(t *testing.T) {
	r := newPlanLinkRig(t)
	r.wire()
	r.pass()
	viaManager := r.create()
	p, err := r.m.Store().CreatePRD("other work", r.repo, "", "", EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	r.wantCounts(2, 2)
	for i, id := range []string{viaManager, p.ID} {
		r.wantFinding(id, PlanLinkFindingOpen)
		cmd := "datawatch plan attach <plan> --automaton " + id
		if a := r.alerts[i]; !strings.HasPrefix(a, "warn|Automaton not linked to a plan|") ||
			!strings.Contains(a, id) || !strings.Contains(a, cmd) {
			t.Fatalf("alert = %q", a)
		}
		if b := r.finding(id).body; !strings.Contains(b, cmd) {
			t.Fatalf("body = %q", b)
		}
	}
	if !strings.Contains(r.alerts[0], "build the thing") || !strings.Contains(r.finding(viaManager).body, "build the thing") {
		t.Fatalf("the Automaton is not named: %q", r.alerts[0])
	}
	r.pass()
	r.pass()
	r.wantCounts(2, 2)
}

func TestPlanLinkWarningLinkedGetsNeitherAndItsFindingCloses(t *testing.T) {
	r := newPlanLinkRig(t)
	r.wire()
	r.pass()
	id := r.create()
	r.linked[id] = true
	r.pass()
	r.wantFinding(id, PlanLinkFindingFixed)
	r.linked[id] = false
	r.pass()
	r.wantFinding(id, PlanLinkFindingOpen)
	r.wantCounts(1, 1)

	all := newPlanLinkRig(t)
	all.wire()
	all.m.planWarn.hooks.Linked = func(string) bool { return true }
	all.create()
	all.pass()
	all.wantCounts(0, 0)
}

func TestPlanLinkWarningFirstRunRaisesOneSummaryOnce(t *testing.T) {
	r := newPlanLinkRig(t)
	ids := []string{r.create(), r.create(), r.create()}
	held := r.create()
	r.linked[held] = true
	r.wire()
	r.pass()
	r.wantCounts(3, 1)
	for _, id := range ids {
		r.wantFinding(id, PlanLinkFindingOpen)
	}
	want := "warn|Automata not linked to a plan|3 "
	if !strings.HasPrefix(r.alerts[0], want) {
		t.Fatalf("summary = %q, want prefix %q", r.alerts[0], want)
	}
	if !r.markerSeen[0] {
		t.Fatal("the marker must be written before the summary alert is raised")
	}

	r.m = r.open()
	r.wire()
	r.pass()
	r.wantCounts(3, 1)
}

func TestPlanLinkWarningFailedWriteLeavesNoMarker(t *testing.T) {
	r := newPlanLinkRig(t)
	id := r.create()
	r.wire()
	r.failCreate = true
	if err := r.m.CheckPlanLinks(); err == nil {
		t.Fatal("want the write error")
	}
	if r.marker() || len(r.alerts) != 0 {
		t.Fatalf("marker = %v, alerts = %q", r.marker(), r.alerts)
	}
	r.failCreate = false
	r.pass()
	r.wantFinding(id, PlanLinkFindingOpen)
	r.wantCounts(1, 1)
	if !r.marker() {
		t.Fatal("no marker after a clean pass")
	}
}

func TestPlanLinkWarningUnattachedFindingIsAttachedByTheNextPass(t *testing.T) {
	r := newPlanLinkRig(t)
	id := r.create()
	r.wire()
	r.failAttach = true
	if err := r.m.CheckPlanLinks(); err == nil || r.marker() {
		t.Fatalf("err = %v, marker = %v", err, r.marker())
	}
	r.failAttach = false
	r.pass()
	r.wantFinding(id, PlanLinkFindingOpen)
	r.wantCounts(1, 1)
}

func TestPlanLinkWarningDismissedFindingStays(t *testing.T) {
	r := newPlanLinkRig(t)
	r.wire()
	id := r.create()
	r.wantFinding(id, PlanLinkFindingOpen)
	r.finding(id).state = PlanLinkFindingDismissed
	r.pass()
	r.wantFinding(id, PlanLinkFindingDismissed)
	r.linked[id] = true
	r.pass()
	r.wantFinding(id, PlanLinkFindingDismissed)

	r.linked[id] = false
	r.finding(id).automaton = ""
	r.pass()
	if f := r.finding(id); f.automaton != "" || f.state != PlanLinkFindingDismissed {
		t.Fatalf("a dismissed finding was touched: %+v", *f)
	}
}

func TestPlanLinkWarningNoProjectIsAlertedCountedAndRaisedLater(t *testing.T) {
	r := newPlanLinkRig(t)
	r.wire()
	p, err := r.m.Store().CreatePRD("loose work", "", "", "", EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	r.wantCounts(0, 1)
	r.pass()
	r.wantCounts(0, 2)
	if !strings.HasPrefix(r.alerts[1], "warn|Automata not linked to a plan|1 ") || !r.marker() {
		t.Fatalf("alerts = %q, marker = %v", r.alerts, r.marker())
	}
	r.m.Store().WithLock(func() { p.ProjectDir = r.repo })
	r.pass()
	r.wantFinding(p.ID, PlanLinkFindingOpen)
	r.wantCounts(1, 2)
}

func TestPlanLinkWarningTemplatesAndOffRecordsRaiseNothing(t *testing.T) {
	r := newPlanLinkRig(t)
	id := r.create()
	p, _ := r.m.Store().GetPRD(id)
	r.m.Store().WithLock(func() { p.IsTemplate = true })
	r.wire()
	r.pass()
	r.wantCounts(0, 0)

	off := newPlanLinkRig(t)
	off.off = true
	off.wire()
	off.create()
	off.pass()
	off.wantCounts(0, 0)
	if off.marker() {
		t.Fatal("no marker while plan records are off")
	}
}

func TestPlanLinkWarningUnlinkedStillApproves(t *testing.T) {
	r := newPlanLinkRig(t)
	r.wire()
	id := r.create()
	r.wantFinding(id, PlanLinkFindingOpen)
	p, _ := r.m.Store().GetPRD(id)
	r.m.Store().WithLock(func() {
		p.Status = PRDNeedsReview
		p.Story = []Story{{ID: "s1", PRDID: id, Title: "story", Tasks: []Task{{ID: "t1", PRDID: id, Title: "task", Spec: "do it"}}}}
	})
	got, err := r.m.Approve(id, "operator", "")
	if err != nil || got.Status != PRDApproved {
		t.Fatalf("approve: %v %+v", err, got)
	}
}
