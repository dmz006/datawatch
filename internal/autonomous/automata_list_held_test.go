package autonomous

import "testing"

// docs/api/autonomous.md (Automata list, status=<list>): the filter matches the displayed status, so a held Automaton must show as held.
func TestAutomataSummaryShowsHeldAutomatonAsHeld(t *testing.T) {
	m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	prds := makeAutomationMemberPRDs(t, m, 2)
	prds[0].Status = PRDHeld
	if err := m.Store().SavePRD(prds[0]); err != nil {
		t.Fatal(err)
	}
	var shown []string
	for _, p := range m.Store().ListPRDs() {
		if row := BuildSummaryRow(p); row.EffectiveStatus == string(PRDHeld) {
			shown = append(shown, row.ID)
		}
	}
	if len(shown) != 1 || shown[0] != prds[0].ID {
		t.Fatalf("held rows = %v, want only %s", shown, prds[0].ID)
	}
}
