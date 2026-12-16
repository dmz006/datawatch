package autonomous

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

// decisionReopened is the kind older records already hold, so it is the same whether or not a block stays.
const decisionReopened = "reopened"

// A branch is followed while its join waits, whatever blocked the Automation: a fired join has moved on without it.
func reopenable(a *Automation, mem *AutomationMember) bool {
	if mem == nil || (mem.Status != MemberBlocked && mem.Status != MemberFailed) {
		return false
	}
	switch mem.Outcome {
	case string(PRDCancelled), string(PRDArchived), string(PRDRejected),
		string(PRDBlocked), string(PRDApproved), string(PRDFailed), "start-error":
	default:
		return false
	}
	if j := joinOf(a, mem.ID); j != nil {
		if a.Status != AutomationActive && a.Status != AutomationBlocked {
			return false
		}
		if j.Status == MemberRunning {
			return true
		}
		return a.Status == AutomationBlocked && j.Status == MemberBlocked && j.Outcome == "not-satisfied"
	}
	if a.Status != AutomationBlocked {
		return false
	}
	if automationIsLinear(a) {
		return a.CurrentMemberID == mem.ID
	}
	return mem.EdgeTaken == "" || edgeTarget(mem, mem.EdgeTaken) == ""
}

// A join that still waits is not what blocked the Automation, so following its branch must lift nothing.
func blockedForAnotherCause(a *Automation, memID string) bool {
	j := joinOf(a, memID)
	return a.Status == AutomationBlocked && j != nil && j.Status == MemberRunning
}

// rewaitJoin puts a branch's unsatisfied join back to waiting; without this the
// end of the member run again is never evaluated.
func rewaitJoin(a *Automation, memID string) {
	j := joinOf(a, memID)
	if j == nil {
		return
	}
	if j.Status == MemberBlocked {
		j.Status = MemberRunning
		j.Outcome = ""
		j.FinishedAt = nil
	}
	_, _, chain := branchChainOf(a, memID)
	after := false
	for _, id := range chain {
		if m := automationMember(a, id); after && m != nil && m.Status == MemberSkipped && m.Outcome == "branch-failed" {
			m.Status = MemberPending
			m.Outcome = ""
			m.FinishedAt = nil
		}
		after = after || id == memID
	}
}

// The start mark is claimed around the write, so a start the coordinator itself has in flight
// (whose running event this is) or an overlapping reopen is not treated as a second run.
func (c *Coordinator) onMemberReopened(autoID, prdID string) {
	a, ok := c.m.automations.Get(autoID)
	if !ok || !reopenable(a, memberByPRD(a, prdID)) {
		return
	}
	release, ok := c.claimStart(prdID)
	if !ok {
		return
	}
	defer release()

	name, _, _ := c.prdState(prdID)
	for attempt := 0; attempt < coordinatorCASRetries; attempt++ {
		a, ok := c.m.automations.Get(autoID)
		if !ok || !reopenable(a, memberByPRD(a, prdID)) {
			return
		}
		var memID, outcome string
		updated, err := c.m.automations.Update(a.ID, a.Version, func(cur *Automation) error {
			mem := memberByPRD(cur, prdID)
			if !reopenable(cur, mem) {
				return errStaleStep
			}
			memID, outcome = mem.ID, mem.Outcome
			mem.Status = MemberRunning
			mem.FinishedAt = nil
			mem.Outcome = ""
			mem.EdgeTaken = ""
			then := "the Automation stays blocked for its other cause"
			if !blockedForAnotherCause(cur, mem.ID) {
				then = "the chain resumed"
				cur.Status = AutomationActive
				cur.IdleSince = nil
			}
			rewaitJoin(cur, mem.ID)
			if !isLiveCursor(cur, mem.ID) {
				addCursor(cur, mem.ID)
			}
			if !automationIsLinear(cur) {
				cur.CurrentMemberID = firstCursor(cur.ActiveCursors)
			}
			cur.Decisions = trimDecisions(append(cur.Decisions, Decision{
				At: c.now(), Kind: decisionReopened, Actor: coordinatorActor,
				Note: fmt.Sprintf("Automaton reopened: member %s was run again after it ended %s; %s", name, outcome, then),
			}))
			return nil
		})
		if err != nil {
			if strings.HasPrefix(err.Error(), "409") {
				continue // version moved: re-read and re-evaluate
			}
			if !errors.Is(err, errStaleStep) {
				log.Printf("[autonomous] automation %s reopen on member %s: %v", autoID, prdID, err)
			}
			return
		}
		c.audit("automation_reopened", map[string]any{
			"automation_id": updated.ID, "member": memID, "prd_id": prdID,
			"actor": coordinatorActor, "at": time.Now().UTC().Format(time.RFC3339),
		})
		return
	}
	log.Printf("[autonomous] automation %s: reopen on member %s dropped after %d version conflicts", autoID, prdID, coordinatorCASRetries)
}
