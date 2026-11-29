package autonomous

import (
	"testing"
)

func TestBootResume_PlanningPRDKillsItsOrphanDecomposeSession(t *testing.T) {
	m, api, _, _ := apiFixture(t)
	// The restart starts the decompose in the background. Hold it until the test
	// ends: this test reads the state right after boot-resume, and a planner that
	// had already finished would have moved the Automaton on.
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	m.decompose = func(DecomposeRequest) (string, error) {
		<-release
		return `{"title":"T","stories":[{"title":"S","tasks":[{"title":"Task","spec":"do it"}]}]}`, nil
	}
	prd, _ := m.CreatePRD("s", "/w/proj", "opencode", "", EffortNormal)
	other, _ := m.CreatePRD("s2", "/w/proj", "opencode", "", EffortNormal)
	// No planner record is set, so without the restart flag boot-resume would
	// restart planning once. The flag is set here so the case under test is
	// the orphan kill followed by the reset to draft.
	for _, id := range []string{prd.ID, other.ID} {
		p, _ := m.Store().GetPRD(id)
		p.Status = PRDPlanning
		p.PlanningRestartedOnce = true
		_ = m.Store().SavePRD(p)
	}
	live := map[string][]string{prd.ID: {"dec-1"}, other.ID: {"dec-2", "dec-3"}}
	var killed []string
	m.SetDecomposeSessionsFn(func(id string) []string { return live[id] })
	m.SetSessionKillerFn(func(id, _, _ string) error { killed = append(killed, id); return nil })

	api.resumeRunningPRDs()

	if len(killed) != 3 {
		t.Fatalf("want all 3 orphan decompose sessions killed, got %v", killed)
	}
	for _, id := range []string{prd.ID, other.ID} {
		p, _ := m.Store().SnapshotPRD(id)
		if p.Status != PRDPlanning {
			t.Fatalf("prd %s should stay in planning, got %s", id, p.Status)
		}
	}
}

func TestDecomposeRequest_CarriesPRDID(t *testing.T) {
	m, _, _, _ := apiFixture(t)
	var got string
	m.decompose = func(r DecomposeRequest) (string, error) {
		got = r.PRDID
		return `{"title":"T","stories":[{"title":"S","tasks":[{"title":"Task","spec":"do it"}]}]}`, nil
	}
	prd, _ := m.CreatePRD("s", "/w/proj", "opencode", "", EffortNormal)
	if _, err := m.Decompose(prd.ID); err != nil {
		t.Fatal(err)
	}
	if got != prd.ID {
		t.Fatalf("decompose request PRDID = %q, want %q", got, prd.ID)
	}
}

func TestBootResume_CancelledPRDKillsLiveDecomposeSessionWithoutRedecompose(t *testing.T) {
	m, api, _, _ := apiFixture(t)
	prd, _ := m.CreatePRD("s", "/w/proj", "opencode", "", EffortNormal)
	p, _ := m.Store().GetPRD(prd.ID)
	p.Status = PRDCancelled
	_ = m.Store().SavePRD(p)

	decomposeCalls := 0
	m.decompose = func(r DecomposeRequest) (string, error) {
		decomposeCalls++
		return `{"title":"T","stories":[{"title":"S","tasks":[{"title":"Task","spec":"do it"}]}]}`, nil
	}
	live := map[string][]string{prd.ID: {"dec-cancelled-1"}}
	var killed []string
	m.SetDecomposeSessionsFn(func(id string) []string { return live[id] })
	m.SetSessionKillerFn(func(id, _, _ string) error { killed = append(killed, id); return nil })

	api.resumeRunningPRDs()

	if len(killed) != 1 || killed[0] != "dec-cancelled-1" {
		t.Fatalf("want live decompose session killed, got %v", killed)
	}
	if decomposeCalls > 1 {
		t.Fatalf("decompose invoked %d times for a cancelled PRD, want 0", decomposeCalls)
	}
	got, _ := m.Store().GetPRD(prd.ID)
	if got.Status != PRDCancelled {
		t.Fatalf("status = %s, want %s", got.Status, PRDCancelled)
	}
}

func TestBootResume_CancelledPRDWithNoSessionsIsNoOp(t *testing.T) {
	m, api, _, _ := apiFixture(t)
	prd, _ := m.CreatePRD("s", "/w/proj", "opencode", "", EffortNormal)
	p, _ := m.Store().GetPRD(prd.ID)
	p.Status = PRDCancelled
	_ = m.Store().SavePRD(p)

	var killed []string
	m.SetDecomposeSessionsFn(func(string) []string { return nil })
	m.SetSessionKillerFn(func(id, _, _ string) error { killed = append(killed, id); return nil })

	api.resumeRunningPRDs()
	api.resumeRunningPRDs()

	if len(killed) != 0 {
		t.Fatalf("no live sessions, but killed %v", killed)
	}
	got, _ := m.Store().GetPRD(prd.ID)
	if got.Status != PRDCancelled {
		t.Fatalf("status = %s, want %s", got.Status, PRDCancelled)
	}
}

func TestBootResume_PlanningPRDContrastStillResetsToDraft(t *testing.T) {
	m, api, _, _ := apiFixture(t)
	prd, _ := m.CreatePRD("s", "/w/proj", "opencode", "", EffortNormal)
	p, _ := m.Store().GetPRD(prd.ID)
	p.Status = PRDPlanning
	p.PlanningRestartedOnce = true // restart already used: reset to draft, no new planner
	_ = m.Store().SavePRD(p)

	decomposeCalls := 0
	m.decompose = func(r DecomposeRequest) (string, error) {
		decomposeCalls++
		return `{}`, nil
	}
	live := map[string][]string{prd.ID: {"dec-planning-1"}}
	var killed []string
	m.SetDecomposeSessionsFn(func(id string) []string { return live[id] })
	m.SetSessionKillerFn(func(id, _, _ string) error { killed = append(killed, id); return nil })

	api.resumeRunningPRDs()

	if len(killed) != 1 || killed[0] != "dec-planning-1" {
		t.Fatalf("want planning orphan killed, got %v", killed)
	}
	if decomposeCalls != 0 {
		t.Fatalf("decompose invoked %d times on boot-resume, want 0", decomposeCalls)
	}
	// The restarted planner writes the stored record from its own goroutine.
	got, _ := m.Store().SnapshotPRD(prd.ID)
	if got.Status != PRDPlanning {
		t.Fatalf("status = %s, want %s", got.Status, PRDPlanning)
	}
}
