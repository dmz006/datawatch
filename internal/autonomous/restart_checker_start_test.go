// A restart adopts a checker session (AI verifier or guardrail judge) only if
// its agent started. A session the daemon was killed in the middle of
// starting is a bare shell: waiting on it checks nothing.

package autonomous

import (
	"strings"
	"testing"
	"time"
)

func noStartSampleGap(t *testing.T) {
	t.Helper()
	old := agentStartSampleGap
	agentStartSampleGap = 0
	t.Cleanup(func() { agentStartSampleGap = old })
}

func TestRestartEndsVerifierWhoseAgentNeverStarted(t *testing.T) {
	noStartSampleGap(t)
	for name, recorded := range map[string]string{"found by name": "", "recorded on the task": "v-shell"} {
		t.Run(name, func(t *testing.T) {
			m, prd, ids := reconcileFixture(t, TaskVerifying)
			m.store.MutateTask(ids[0], func(tk *Task) {
				tk.SessionID, tk.VerifierSessionID = "worker-gone", recorded
				tk.AttemptCommitSHAs = []string{"aaa"}
			})
			h := &fakeVerifierHost{live: []VerifierSession{{ID: "v-shell", TaskID: ids[0], Started: time.Now()}}}
			m.SetSessionAgentStartedFn(func(string) bool { return false })
			m.SetSessionAliveFn(func(id string) bool {
				for _, s := range h.live {
					if s.ID == id {
						return true
					}
				}
				return false
			})
			m.SetSessionOutputFn(func(string) (string, bool) { return "DATAWATCH_COMPLETE: done\n", true })

			m.ReconcileVerifiers(h)
			if got := strings.Join(h.endedIDs(), ","); got != "v-shell" {
				t.Fatalf("ended = %q, want the checker whose agent never started", got)
			}
			if len(h.bound) != 0 {
				t.Fatalf("a checker that never started was adopted: %v", h.bound)
			}
			tk, _ := m.Store().TaskSnapshot(ids[0])
			if tk.VerifierSessionID != "" {
				t.Fatalf("the task still waits on %q", tk.VerifierSessionID)
			}
			// The resume then checks the task again, with a new checker.
			p, _ := m.Store().GetPRD(prd.ID)
			m.resetInProgressTasksForResume(p)
			tk, _ = m.Store().TaskSnapshot(ids[0])
			if tk.Status != TaskVerifying || tk.SessionID != "worker-gone" || tk.RetryCount != 0 {
				t.Fatalf("task = %s session=%q retries=%d, want verifying, same worker, no retry", tk.Status, tk.SessionID, tk.RetryCount)
			}
		})
	}
}

func TestRestartAdoptsVerifierWhoseAgentStarted(t *testing.T) {
	noStartSampleGap(t)
	m, _, ids := reconcileFixture(t, TaskVerifying)
	m.SetSessionAgentStartedFn(func(id string) bool { return id == "v-run" })
	h := &fakeVerifierHost{live: []VerifierSession{{ID: "v-run", TaskID: ids[0], Started: time.Now()}}}
	acts := m.ReconcileVerifiers(h)
	if len(acts) != 1 || acts[0].Kind != verifierActionAdopt || len(h.ended) != 0 {
		t.Fatalf("actions = %+v ended = %v, want one adopt", acts, h.ended)
	}
}

// An older verifier that did start is not given up for a newer one that never
// did.
func TestRestartKeepsTheStartedVerifierOverANewerBareShell(t *testing.T) {
	noStartSampleGap(t)
	m, _, ids := reconcileFixture(t, TaskVerifying)
	m.SetSessionAgentStartedFn(func(id string) bool { return id == "v-run" })
	now := time.Now()
	h := &fakeVerifierHost{live: []VerifierSession{
		{ID: "v-run", TaskID: ids[0], Started: now.Add(-time.Minute)},
		{ID: "v-shell", TaskID: ids[0], Started: now},
	}}
	m.ReconcileVerifiers(h)
	if got := strings.Join(h.endedIDs(), ","); got != "v-shell" {
		t.Fatalf("ended = %q, want v-shell", got)
	}
	if h.bound[VerifyHolder(ids[0])] != "v-run" {
		t.Fatalf("bound = %v, want v-run", h.bound)
	}
}

func TestRestartEndsJudgeWhoseAgentNeverStarted(t *testing.T) {
	noStartSampleGap(t)
	m, _, ids := reconcileFixture(t, TaskVerifying)
	m.SetSessionAgentStartedFn(func(string) bool { return false })
	h := &fakeJudgeStartHost{live: []JudgeSession{{ID: "j-shell", UnitID: ids[0], Started: time.Now()}}}
	m.ReconcileJudges(h)
	if len(h.ended) != 1 || h.ended[0] != "j-shell" {
		t.Fatalf("ended = %v, want j-shell", h.ended)
	}
	if len(h.bound) != 0 || m.adoptedJudge(ids[0]) != "" {
		t.Fatalf("a judge that never started was adopted: bound=%v adopted=%q", h.bound, m.adoptedJudge(ids[0]))
	}
}

type fakeJudgeStartHost struct {
	live  []JudgeSession
	ended []string
	bound []string
}

func (h *fakeJudgeStartHost) LiveJudges() []JudgeSession { return h.live }
func (h *fakeJudgeStartHost) End(id, _ string) error {
	h.ended = append(h.ended, id)
	return nil
}
func (h *fakeJudgeStartHost) BindLease(_, id string) { h.bound = append(h.bound, id) }
