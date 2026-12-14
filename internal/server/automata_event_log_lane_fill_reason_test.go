package server

import (
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
)

// 10-F029: the event row shows the lane-fill refusal reason (86dc0001 item 5).
func TestAutomataEventRowShowsTheLaneFillRefusalReason(t *testing.T) {
	at := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	const text = "waiting on Automaton auto-3 to merge"
	got, err := AutomataEventsFromLaneFillDecisions(func(int) []autonomous.LaneFillDecision {
		return []autonomous.LaneFillDecision{
			{
				At: at, Action: autonomous.LaneFillActionBlocked, PRDID: "auto-9", Title: "Ship notes",
				Reason: text, Blocker: text, EligibilityReason: "depends_unmerged", RepeatCount: 1, LastSeenAt: at,
			},
			{
				At: at, LaneID: "gpu-1", LaneType: autonomous.LaneTypeGPU,
				Action: autonomous.LaneFillActionBlocked, PRDID: "auto-10",
			},
			{At: at, Action: autonomous.LaneFillActionBlocked, PRDID: "auto-11", EligibilityReason: "held"},
		}
	}, 10)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d events, want 3", len(got))
	}
	if codeOnly := got[2].Summary; !strings.HasSuffix(codeOnly, ": [held]") {
		t.Errorf("row with a code and no text summary = %q, want the code", codeOnly)
	}

	refused := got[0].Summary
	if !strings.Contains(refused, text) || !strings.Contains(refused, "[depends_unmerged]") {
		t.Errorf("refused row summary = %q, want the refusal text %q and its code", refused, text)
	}

	plain := got[1].Summary
	if strings.Contains(plain, "[]") || strings.HasSuffix(plain, ":") || strings.HasSuffix(plain, " ") {
		t.Errorf("row with no reason summary = %q, want no empty reason label", plain)
	}
}

// 10-F029: a refusal the planner gives without a code still shows its reason.
func TestAutomataEventRowShowsTheGPUPreferenceRefusalReason(t *testing.T) {
	cfg := autonomous.LaneFillConfig{GPULanes: 1}
	now := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	decisions := autonomous.PlanLaneFill(autonomous.LaneFillInput{
		Config: cfg, Lanes: autonomous.BuildLanes(cfg, nil, autonomous.LaneEvidence{}).Lanes, Now: now,
		Candidates: []autonomous.LaneFillCandidate{{
			ID: "auto-12", Status: autonomous.PRDApproved, LanePreference: "gpu", Backend: "claude-code", CreatedAt: now,
		}},
	})
	got, err := AutomataEventsFromLaneFillDecisions(func(int) []autonomous.LaneFillDecision { return decisions }, 10)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, ev := range got {
		if ev.Automaton == "auto-12" {
			if !strings.Contains(ev.Summary, "cannot move to the pool") {
				t.Errorf("refused row summary = %q, want the refusal reason", ev.Summary)
			}
			return
		}
	}
	t.Fatalf("no row for the refused Automaton in %+v", got)
}
