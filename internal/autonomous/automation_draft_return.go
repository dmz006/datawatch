// A blocked Automation with no started member can go back to draft, and so can
// one whose cursor sits on a draft member, since that member never started.

package autonomous

import (
	"fmt"
	"strings"
)

// returnToDraftKind is the Decision kind for the return; the audit action is
// controlReturnToDraft (both carry the same meaning, like the other control
// verbs).
const returnToDraftKind = "return_to_draft"

// controlReturnToDraft is the audit action for returning a blocked
// Automation to draft.
const controlReturnToDraft = "automation_return_to_draft"

// checkReturnable reports why a cannot be returned to draft, or nil when it
// is safe to: it is blocked before anything in it started.
func checkReturnable(a *Automation) error {
	for _, mem := range a.Members {
		if mem.StartedAt != nil {
			return fmt.Errorf("409: automation %s has a member that already started; only a blocked automation that never started a member can be returned to draft", a.ID)
		}
	}
	if blockedOnDraftMember(a) {
		return nil
	}
	if a.CurrentMemberID != "" {
		return fmt.Errorf("409: automation %s has a cursor on member %s and is not waiting on a draft member; only a blocked automation that never started a member can be returned to draft", a.ID, a.CurrentMemberID)
	}
	if len(a.ActiveCursors) != 0 {
		return fmt.Errorf("409: automation %s has active cursors %v and is not waiting on a draft member; only a blocked automation that never started a member can be returned to draft", a.ID, a.ActiveCursors)
	}
	return nil
}

func automationNeverStarted(a *Automation) bool {
	for i := range a.Members {
		if !memberUnstarted(&a.Members[i]) || a.Members[i].StartedAt != nil {
			return false
		}
	}
	return true
}

func entryGateNote(name string, status PRDStatus) string {
	return fmt.Sprintf("next member %s is %s", name, status)
}

// Only a draft member is followed or returned with its cursor set; any other
// refused entry keeps the approve notice's "blocked and will not start it".
func blockedOnDraftMember(a *Automation) bool {
	for i := len(a.Decisions) - 1; i >= 0; i-- {
		if a.Decisions[i].Kind == "blocked" {
			return strings.HasSuffix(a.Decisions[i].Note, " is "+string(PRDDraft))
		}
	}
	return false
}

// ReturnAutomationToDraft: a cursor on a draft member is allowed, since that
// wait never started; a started member or any other cursor is refused with 409.
func (m *Manager) ReturnAutomationToDraft(id, actor string, expectedVersion int64) (*Automation, error) {
	if actor == "" {
		actor = "operator"
	}
	// Precheck without a version requirement so the operator always hears the
	// real reason (status or started member) before any CAS applies.
	a, ok := m.automations.Get(id)
	if !ok {
		return nil, fmt.Errorf("404: automation %s not found", id)
	}
	if err := checkControlStatus(a, []AutomationStatus{AutomationBlocked}); err != nil {
		return nil, err
	}
	if err := checkReturnable(a); err != nil {
		return nil, err
	}
	updated, err := m.automations.Update(id, expectedVersion, func(a *Automation) error {
		if a.Status != AutomationBlocked {
			return fmt.Errorf("409: automation %s is %s; only a blocked automation can be returned to draft", a.ID, a.Status)
		}
		if err := checkReturnable(a); err != nil {
			return err
		}
		a.Status = AutomationDraft
		a.IdleSince = nil
		a.ActiveCursors = nil
		a.CurrentMemberID = ""
		a.StartedAt = nil
		a.BudgetState = nil
		for i := range a.Members {
			a.Members[i].Status = MemberPending
			a.Members[i].StartedAt = nil
			a.Members[i].FinishedAt = nil
		}
		controlDecision(a, returnToDraftKind, actor, "returned to draft by "+actor+"; no member had started")
		return nil
	})
	if err != nil {
		return nil, err
	}
	m.controlAudit(controlReturnToDraft, map[string]any{
		"automation_id": id, "actor": actor, "version": updated.Version,
	})
	return updated, nil
}
