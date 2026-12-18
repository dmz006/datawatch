package autonomous

import (
	"strings"
	"testing"
)

// docs/howto/automaton-held-state-questions.md, the five held states: a blocked Automaton gets one question.
func TestHeldQuestionPassRaisesOneQuestionForABlockedAutomatonWithNoTasks(t *testing.T) {
	for _, tc := range []struct {
		name, reason, want string
	}{
		{"with a recorded reason", "waiting for an operator ruling", "waiting for an operator ruling"},
		{"with no recorded reason", "", "no reason was recorded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newAnswerHarness(t, 1)
			h.setMode("on")
			block := func(p *PRD) {
				p.Status = PRDBlocked
				p.BlockedReason = tc.reason
				p.Story = nil
			}
			if tc.reason == "" {
				// SavePRD refuses blocked with no reason (B4-30); an Automaton saved before
				// that rule can still carry none on disk, so write it through the unchecked path.
				if _, err := h.m.store.MutatePRDErr(h.prds[0].ID, func(p *PRD) bool { block(p); return true }); err != nil {
					t.Fatal(err)
				}
			} else {
				h.setPRD(0, block)
			}

			h.c.heldQuestionPass()
			h.c.heldQuestionPass()

			opens := h.openHeld()
			if len(opens) != 1 {
				t.Fatalf("open held questions after two runs = %d, want 1: %+v", len(opens), opens)
			}
			q := opens[0]
			wantQuestion(t, q, "held:"+h.prds[0].ID+":"+string(HeldBlocked))
			if !strings.Contains(q.Text, tc.want) {
				t.Errorf("question text does not name the reason %q: %q", tc.want, q.Text)
			}
			ids := strings.Join(openOptionIDs(q), ",")
			if !strings.Contains(ids, HeldOptionRetry) || !strings.Contains(ids, HeldOptionCancel) {
				t.Errorf("options = %s, want retry and cancel among them", ids)
			}
		})
	}
}
