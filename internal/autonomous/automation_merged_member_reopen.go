// Reopened-member handling in the Automation coordinator. A member PRD that
// ended cancelled, blocked, errored or failed (so its Automation went blocked on
// it) and is then run again must be followed: the member goes back to running
// and the Automation back to active, as if the operator had resumed it. A
// reopened member never revives an Automation that is cancelled, completed,
// paused or otherwise not blocked on that member.
package autonomous

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

// decisionReopened is the Automation Decision kind recorded when a member that
// ended the chain was run again and the chain resumed.
const decisionReopened = "reopened"

// reopenable reports whether a is blocked on member mem because the member PRD
// ended cancelled, blocked, errored or failed. A linear Automation must still hold its
// cursor on mem; the other Automation statuses (active, paused, cancelled,
// completed, ...) are never reopened.
func reopenable(a *Automation, mem *AutomationMember) bool {
	if a.Status != AutomationBlocked || mem == nil || (mem.Status != MemberBlocked && mem.Status != MemberFailed) {
		return false
	}
	switch mem.Outcome {
	case string(PRDCancelled), string(PRDArchived), string(PRDRejected),
		string(PRDBlocked), string(PRDApproved), string(PRDFailed), "start-error":
	default:
		return false
	}
	if automationIsLinear(a) {
		return a.CurrentMemberID == mem.ID
	}
	if j := joinOf(a, mem.ID); j != nil {
		return j.Status == MemberBlocked && j.Outcome == "not-satisfied"
	}
	return mem.EdgeTaken == "" || edgeTarget(mem, mem.EdgeTaken) == ""
}

// rewaitJoin puts a branch's unsatisfied join back to waiting; without this the
// end of the member run again is never evaluated.
func rewaitJoin(a *Automation, memID string) {
	j := joinOf(a, memID)
	if j == nil || j.Status != MemberBlocked || j.Outcome != "not-satisfied" {
		return
	}
	j.Status = MemberRunning
	j.Outcome = ""
	j.FinishedAt = nil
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

// onMemberReopened handles a member PRD moving back to running. When the
// Automation is blocked on that member because it ended, it sets the
// member running, the Automation active and records a Decision. It starts
// nothing: the member is already running. The start mark is claimed around the
// write, so a start the coordinator itself has in flight (whose running event
// this is) or an overlapping reopen is not treated as a second run.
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
			rewaitJoin(cur, mem.ID)
			if !isLiveCursor(cur, mem.ID) {
				addCursor(cur, mem.ID)
			}
			if !automationIsLinear(cur) {
				cur.CurrentMemberID = firstCursor(cur.ActiveCursors)
			}
			cur.Status = AutomationActive
			cur.IdleSince = nil
			cur.Decisions = trimDecisions(append(cur.Decisions, Decision{
				At: c.now(), Kind: decisionReopened, Actor: coordinatorActor,
				Note: fmt.Sprintf("Automaton reopened: member %s was run again after it ended %s; the chain resumed", name, outcome),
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
