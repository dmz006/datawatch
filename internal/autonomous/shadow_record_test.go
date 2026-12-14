package autonomous

import "testing"

// Source: docs/datawatch-definitions.md, "Recorded, not delivered": a bug is recorded only while its Automaton is not finished.
func TestShadowRecordOnlyAnUnfinishedAutomatonFilesABug(t *testing.T) {
	for status, want := range map[PRDStatus]int{
		PRDCompleted: 0, PRDCancelled: 0, PRDRejected: 0, PRDArchived: 0,
		PRDDraft: 1, PRDRunning: 1, PRDBlocked: 1, PRDHeld: 1,
	} {
		t.Run(string(status), func(t *testing.T) {
			m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
			if err != nil {
				t.Fatal(err)
			}
			filed := 0
			m.SetDefectFiledHook(func(Defect) { filed++ })
			prd, err := m.CreatePRD("add a dark theme option to the settings page", t.TempDir(), "opencode", "", EffortNormal)
			if err != nil {
				t.Fatal(err)
			}
			if !m.Store().MutatePRD(prd.ID, func(p *PRD) bool { p.Status = status; return true }) {
				t.Fatal("status not set")
			}
			if _, err := NewAPI(m).SetPRDKind(prd.ID, "bug"); err != nil {
				t.Fatal(err)
			}
			if got, _ := m.Store().GetPRD(prd.ID); got.Status != status || got.Kind != PRDKindBug {
				t.Fatalf("status %q kind %q: the case is not set up", got.Status, got.Kind)
			}
			if filed != want {
				t.Fatalf("a %s Automaton changed to kind bug filed %d, want %d", status, filed, want)
			}
		})
	}
}
