package main

import (
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

// Source: docs/howto/worker-session-profiles.md, "How a profile is resolved": a launch resolves its profile by name, the Automaton's worker_profile second after the task's own.
func TestPlannerSessionCarriesTheAutomatonWorkerProfile(t *testing.T) {
	m, err := autonomouspkg.NewManager(t.TempDir(), autonomouspkg.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	prd, err := m.CreatePRD("spec", "", "claude-code", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetPRDWorkerProfile(prd.ID, "minimal"); err != nil {
		t.Fatal(err)
	}
	tags := plannerLaunchTags(m, prd.ID)
	if tags.Profile == nil || tags.Profile.Name != "minimal" {
		t.Fatalf("planner tags profile = %+v, want the Automaton's minimal profile", tags.Profile)
	}
}

// Source: docs/howto/worker-session-profiles.md, "How a profile is resolved": a tier that is unset is skipped, so an Automaton with no profile leaves the launch as it was.
func TestPlannerSessionWithoutAnAutomatonProfileUsesTheDefaults(t *testing.T) {
	m, err := autonomouspkg.NewManager(t.TempDir(), autonomouspkg.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	prd, err := m.CreatePRD("spec", "", "claude-code", "", "")
	if err != nil {
		t.Fatal(err)
	}
	got := plannerLaunchTags(m, prd.ID)
	want := launchTagsForDecompose(prd.ID)
	if got.Role != want.Role || got.Kind != want.Kind || got.Automaton != want.Automaton || got.Profile != nil {
		t.Fatalf("planner tags = %+v, want %+v", got, want)
	}
	if got := plannerLaunchTags(m, "no-such-prd"); got.Automaton != "no-such-prd" {
		t.Fatalf("unknown id tags = %+v", got)
	}
	if got := plannerLaunchTags(nil, prd.ID); got.Kind != "decompose" {
		t.Fatalf("nil manager tags = %+v", got)
	}
}

// Source: docs/howto/worker-session-profiles.md, "How a profile is resolved": the kind default comes before the role default.
func TestPlannerLaunchKeepsTheKindDefaultAheadOfTheRoleDefault(t *testing.T) {
	m, err := autonomouspkg.NewManager(t.TempDir(), autonomouspkg.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	m.SetWorkerProfileSettings(func() autonomouspkg.WorkerProfileSettings {
		return autonomouspkg.WorkerProfileSettings{
			RoleDefaults: map[string]string{"planner": "minimal"},
			KindDefaults: map[string]string{"planner": "digest"},
		}
	})
	prd, err := m.CreatePRD("spec", "", "claude-code", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if p := plannerLaunchTags(m, prd.ID).Profile; p != nil && p.Name != "digest" {
		t.Fatalf("planner profile = %q, want the kind default digest", p.Name)
	}
}
