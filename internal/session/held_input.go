// A held message is a pending command schedule: it is listed, cancelled, kept
// across a restart, typed once, and ended with its session like any other.
// A queued command that finds the box in use stays due. A message that was
// sent once, with no schedule of its own, becomes one here.

package session

import (
	"errors"
	"fmt"
	"time"
)

const (
	// SchedKindHeldInput marks a schedule datawatch made to hold a message.
	SchedKindHeldInput = "held_input"
	// RearmStateWaitingInputBox marks a schedule waiting for the input box.
	RearmStateWaitingInputBox = "waiting_input_box"
	heldFireResult            = "held"
	// heldTaskSource is the held source of a session's own task.
	heldTaskSource = "channel-task"
)

// ErrInputHeld is returned when a message was not typed and is now waiting.
var ErrInputHeld = errors.New("held")

// HeldInputError says that a message waits, under which schedule, and why. It
// is both an ErrInputHeld and an ErrInputBoxNotFree.
type HeldInputError struct {
	ScheduleID string
	Reason     string
}

func (e *HeldInputError) Error() string {
	return fmt.Sprintf("not typed yet: %s. datawatch holds it as schedule %s and types it once the input box is known to be empty (list or cancel it with the schedule commands)", e.Reason, e.ScheduleID)
}

func (e *HeldInputError) Is(target error) bool {
	return target == ErrInputHeld || target == ErrInputBoxNotFree
}

// HoldIfBusy runs send, which types input into session id, for a message sent
// once: when the input box is not free the message is kept, and the error says
// where it waits. The caller passes its own SendInput call as send, so every
// place that types stays where the call-site audit sees it. A person's own
// send is never held.
func (m *Manager) HoldIfBusy(id, input, source string, send func() error) error {
	return m.holdIfBusy(id, input, source, IsAutomatedInputSource(source), send)
}

// HoldToolIfBusy is HoldIfBusy for the input of an MCP tool.
func (m *Manager) HoldToolIfBusy(id, input, source string, send func() error) error {
	return m.holdIfBusy(id, input, source, true, send)
}

func (m *Manager) holdIfBusy(id, input, source string, guarded bool, send func() error) error {
	if guarded && m.schedStore != nil {
		// A later message does not overtake one that is already waiting. A
		// signalled worker is held nothing: send refuses it (finish_signal_send.go).
		if sess, ok := m.resolveSessionID(id); ok && m.FinishRefusal(id) == nil {
			snap := m.store.Snapshot(sess)
			if needsFreeBox(source, guarded, &snap) && takesInput(snap.State) && m.schedStore.hasHeld(snap.FullID) {
				return m.holdInput(snap.FullID, input, source, "an earlier message is still waiting for this session")
			}
		}
	}
	err := send()
	if !errors.Is(err, ErrInputBoxNotFree) || m.schedStore == nil {
		return err
	}
	sess, ok := m.resolveSessionID(id)
	if !ok {
		return err
	}
	return m.holdInput(sess.FullID, input, source, InputWaitReason(err))
}

func (m *Manager) resolveSessionID(id string) (*Session, bool) {
	if sess, ok := m.store.Get(id); ok {
		return sess, true
	}
	return m.store.GetByShortID(id)
}

// holdInput keeps input for fullID. The same text already waiting there is not
// kept twice.
func (m *Manager) holdInput(fullID, input, source, reason string) error {
	filterID, _ := filterSourceID(source)
	sc, err := m.schedStore.addHeld(fullID, input, source, filterID, reason, time.Now(), false)
	if err != nil {
		return fmt.Errorf("%w: %s; it could not be held either: %v", ErrInputBoxNotFree, reason, err)
	}
	m.noteScheduleHeld(m.schedStore, sc.ID, reason)
	return &HeldInputError{ScheduleID: sc.ID, Reason: reason}
}

// noteScheduleHeld records why a schedule waits and alerts once for the wait.
func (m *Manager) noteScheduleHeld(store *ScheduleStore, id, reason string) {
	m.mu.Lock()
	hook := m.schedAlertHook
	m.mu.Unlock()
	// With no hook yet (daemon still starting) the alert is still owed.
	held, alert, err := store.noteHeld(id, reason, time.Now(), hook != nil)
	if err != nil {
		fmt.Printf("[schedule] hold [%s]: %v\n", id, err)
		return
	}
	if alert {
		fmt.Printf("[schedule] [%s] waits for the input box: %s\n", id, reason)
		hook(ScheduleAlert{Schedule: held, InputBox: true})
	}
}

func (s *ScheduleStore) hasHeld(fullID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sc := range s.entries {
		if sc.State == SchedPending && sc.Kind == SchedKindHeldInput && sc.SessionID == fullID {
			return true
		}
	}
	return false
}

// TaskWaitsForBox reports that datawatch still has the task of this session
// (full or short id) to type, because its input box is in use: the task is
// held, or a delivery is waiting on the box now. Such a worker has had nothing
// to start on, so nothing may end it for being silent.
func (m *Manager) TaskWaitsForBox(sessionID string) bool {
	sess, ok := m.resolveSessionID(sessionID)
	if !ok {
		return false
	}
	if _, waiting := m.boxWaiting.Load(sess.FullID); waiting {
		return true
	}
	return m.schedStore.taskIsHeld(sess.FullID)
}

// setBoxWaiting records whether the delivery running for fullID last found
// text that is not its own in the input box.
func (m *Manager) setBoxWaiting(fullID string, waiting bool) {
	if waiting {
		m.boxWaiting.Store(fullID, true)
		return
	}
	m.boxWaiting.Delete(fullID)
}

// taskIsHeld reports that fullID's task waits as a held message.
func (s *ScheduleStore) taskIsHeld(fullID string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sc := range s.entries {
		if sc.State == SchedPending && sc.HeldSource == heldTaskSource && sc.SessionID == fullID {
			return true
		}
	}
	return false
}

func (s *ScheduleStore) addHeld(fullID, input, source, filterID, reason string, now time.Time, notTypedAgain bool) (ScheduledCommand, error) {
	s.mu.Lock()
	for _, sc := range s.entries {
		if sc.State == SchedPending && sc.Kind == SchedKindHeldInput && sc.SessionID == fullID &&
			sc.Command == input && sc.FilterID == filterID {
			var err error
			if notTypedAgain && !sc.NotTypedAgain {
				sc.NotTypedAgain = true
				err = s.save()
			}
			out := *sc
			s.mu.Unlock()
			return out, err
		}
	}
	s.mu.Unlock()
	if err := s.checkTarget(fullID, "", input); err != nil {
		return ScheduledCommand{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id, err := randomID()
	if err != nil {
		return ScheduledCommand{}, err
	}
	sc := &ScheduledCommand{ID: id, SessionID: fullID, Command: input, FilterID: filterID,
		Kind: SchedKindHeldInput, HeldSource: source, NotTypedAgain: notTypedAgain, RunAt: now, State: SchedPending, CreatedAt: now,
		// In the first write, so no reader or restart finds a held message without its reason.
		HeldSince: &now, RearmState: RearmStateWaitingInputBox, LastError: reason, LastFireResult: heldFireResult}
	s.entries = append(s.entries, sc)
	if err := s.save(); err != nil {
		s.entries = s.entries[:len(s.entries)-1]
		return ScheduledCommand{}, err
	}
	return *sc, nil
}

// noteHeld marks a pending schedule as waiting for the input box. alert is
// true the first time in a wait that canAlert is set.
func (s *ScheduleStore) noteHeld(id, reason string, now time.Time, canAlert bool) (held ScheduledCommand, alert bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sc := range s.entries {
		if sc.ID != id || sc.State != SchedPending {
			continue
		}
		changed := false
		if sc.HeldSince == nil {
			at := now
			sc.HeldSince, changed = &at, true
		}
		if sc.RearmState != RearmStateWaitingInputBox || sc.LastError != reason {
			sc.RearmState, sc.LastError, sc.LastFireResult, changed = RearmStateWaitingInputBox, reason, heldFireResult, true
		}
		if canAlert && !sc.HeldAlerted {
			sc.HeldAlerted, alert, changed = true, true, true
		}
		if changed {
			err = s.save()
		}
		return *sc, alert, err
	}
	return ScheduledCommand{}, false, nil
}

// endHold clears what a wait for the input box left on the entry. Callers hold
// the store lock.
func (sc *ScheduledCommand) endHold() {
	sc.HeldSince, sc.HeldAlerted = nil, false
	if sc.RearmState == RearmStateWaitingInputBox {
		sc.RearmState, sc.LastError, sc.LastFireResult = "", "", ""
	}
}
