package autonomous

import (
	"fmt"
	"strings"
)

// DecisionDoerAction is the decision-log kind of a doer or watcher action.
const DecisionDoerAction = "doer_action"

// AppendDoerActionNote writes one doer-action note and returns its id; taskID is
// empty for the Automaton. No doer calls it yet: card B8-20 connects them.
func (m *Manager) AppendDoerActionNote(prdID, taskID, actor, findingKey, action, reason, questionID string) (string, error) {
	p, ok := m.store.GetPRD(prdID)
	if !ok {
		return "", fmt.Errorf("automaton %s not found", prdID)
	}
	actor, action = strings.TrimSpace(actor), strings.TrimSpace(action)
	if actor == "" || action == "" {
		return "", fmt.Errorf("a doer action note needs an actor and an action")
	}
	id := newID()
	now := m.holdNow()
	var missingTask bool
	m.store.WithLock(func() {
		if taskID != "" && !prdHasTask(p, taskID) {
			missingTask = true
			return
		}
		p.Decisions = trimDecisions(append(p.Decisions, Decision{At: now, Kind: DecisionDoerAction, Actor: actor,
			Note: reason, QuestionID: questionID, NoteID: id, TaskID: taskID, FindingKey: findingKey, Action: action}))
	})
	if missingTask {
		return "", fmt.Errorf("task %s not found in automaton %s", taskID, prdID)
	}
	if err := m.store.SavePRD(p); err != nil {
		return "", err
	}
	return id, nil
}

// SetDoerActionOutcome fills in only the outcome of a note; one the 200-entry
// log dropped is reported as not found.
func (m *Manager) SetDoerActionOutcome(prdID, noteID, outcome string) error {
	p, ok := m.store.GetPRD(prdID)
	if !ok {
		return fmt.Errorf("automaton %s not found", prdID)
	}
	found := false
	m.store.WithLock(func() {
		for i := range p.Decisions {
			if p.Decisions[i].Kind == DecisionDoerAction && p.Decisions[i].NoteID == noteID && noteID != "" {
				p.Decisions[i].Outcome = outcome
				found = true
				return
			}
		}
	})
	if !found {
		return fmt.Errorf("doer action note %s not found in automaton %s", noteID, prdID)
	}
	return m.store.SavePRD(p)
}

func prdHasTask(p *PRD, taskID string) bool {
	for _, s := range p.Story {
		for _, t := range s.Tasks {
			if t.ID == taskID {
				return true
			}
		}
	}
	return false
}
