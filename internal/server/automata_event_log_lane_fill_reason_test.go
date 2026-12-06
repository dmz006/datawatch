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
		}
	}, 10)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d events, want 2", len(got))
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
