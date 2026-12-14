// A start the operator pause refuses is a wait, not a failure. Which members
// wait is kept in memory only: the boot reconcile retries every pending one.

package autonomous

import (
	"errors"
	"fmt"
	"log"
)

// pauseWait names one Automation member the operator pause is holding.
type pauseWait struct{ autoID, memberID string }

// waitOutPause puts a member whose start the operator pause refused back to
// pending. It reports false when err is any other failure.
func (c *Coordinator) waitOutPause(autoID string, s memberStart, err error) bool {
	var refused *pauseRefusedError
	if !errors.As(err, &refused) {
		return false
	}
	c.mu.Lock()
	if c.pauseHeld == nil {
		c.pauseHeld = map[pauseWait]struct{}{}
	}
	c.pauseHeld[pauseWait{autoID, s.memberID}] = struct{}{}
	c.mu.Unlock()
	_, uerr := c.m.automations.Update(autoID, 0, func(a *Automation) error {
		mem := automationMember(a, s.memberID)
		if mem == nil || mem.Status != MemberRunning || !isLiveCursor(a, s.memberID) {
			return errStaleStep
		}
		mem.Status = MemberPending
		mem.StartedAt = nil
		a.Decisions = trimDecisions(append(a.Decisions, Decision{At: c.now(), Kind: "advance", Actor: coordinatorActor, Note: fmt.Sprintf("member %s waits for the operator pause to end", s.name)}))
		return nil
	})
	if uerr != nil && !errors.Is(uerr, errStaleStep) {
		log.Printf("[autonomous] automation %s: hold member %s for the pause: %v", autoID, s.memberID, uerr)
	}
	return true
}

func (c *Coordinator) pauseHolds(autoID, memID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, held := c.pauseHeld[pauseWait{autoID, memID}]
	return held
}

// pauseStillHolds reports a member the pause refused whose pause has not ended,
// so that retrying it would only write the same wait again.
func (c *Coordinator) pauseStillHolds(autoID string, mem *AutomationMember) bool {
	if !c.pauseHolds(autoID, mem.ID) {
		return false
	}
	prd, ok := c.m.store.GetPRD(mem.PRDID)
	return ok && c.m.refusePaused(prd) != nil
}

// checkPauseWaits starts, in member order, the held members whose pause has
// ended, and forgets those that no longer wait.
func (c *Coordinator) checkPauseWaits() {
	if c == nil {
		return
	}
	c.mu.Lock()
	waits := make(map[string][]string)
	for w := range c.pauseHeld {
		waits[w.autoID] = append(waits[w.autoID], w.memberID)
	}
	c.mu.Unlock()
	for autoID, ids := range waits {
		if a, ok := c.m.automations.Get(autoID); ok {
			ids = byMemberOrder(a, ids)
		}
		for _, id := range ids {
			c.checkPauseWait(autoID, id)
		}
	}
}

func (c *Coordinator) checkPauseWait(autoID, memID string) {
	a, ok := c.m.automations.Get(autoID)
	var mem *AutomationMember
	if ok {
		mem = automationMember(a, memID)
	}
	if mem == nil || !isLiveCursor(a, memID) || !memberUnstarted(mem) || (a.Status != AutomationActive && a.Status != AutomationPaused) {
		c.mu.Lock()
		delete(c.pauseHeld, pauseWait{autoID, memID})
		c.mu.Unlock()
		return
	}
	if _, status, ok := c.prdState(mem.PRDID); ok && status == PRDRunning {
		return // run by hand: its own end advances the Automation
	}
	c.startPending(a, mem)
}

// markSlotWait stores the slot wait of a member that has none (the pause
// refused it): without it no finishing member would start it after a restart.
func (c *Coordinator) markSlotWait(autoID, memID string) {
	_, err := c.m.automations.Update(autoID, 0, func(a *Automation) error {
		cur := automationMember(a, memID)
		if a.Status != AutomationActive || cur == nil || !memberUnstarted(cur) || cur.WaitingForSlot || slotAdmitted(a, memID) {
			return errStaleStep
		}
		cur.WaitingForSlot = true
		a.Decisions = trimDecisions(append(a.Decisions, Decision{At: c.now(), Kind: "waiting", Actor: coordinatorActor, Note: fmt.Sprintf("member %s %s", memID, SlotWaitReason)}))
		return nil
	})
	if err != nil && !errors.Is(err, errStaleStep) {
		log.Printf("[autonomous] automation %s: member %s waits for a slot: %v", autoID, memID, err)
	}
}
