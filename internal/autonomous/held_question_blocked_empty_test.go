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
			h.setPRD(0, func(p *PRD) {
				p.Status = PRDBlocked
				p.BlockedReason = tc.reason
				p.Story = nil
			})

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
