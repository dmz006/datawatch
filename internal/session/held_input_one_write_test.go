package session

import (
	"path/filepath"
	"testing"
)

// Source: datawatch-definitions "Input box check": a held message is a pending schedule in waiting_input_box.
func TestHeldMessageIsNeverListedWithoutItsReason(t *testing.T) {
	const fullID = "testhost-ab12"
	for name, hold := range map[string]func(*Manager){
		"a message for a busy box":         func(m *Manager) { _ = m.holdInput(fullID, "a message", "schedule", reasonBoxHoldsText) },
		"a task not shown to have arrived": func(m *Manager) { _ = m.holdUnshownTask(fullID, "the screen was unreadable") },
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := newTestManagerWithFake(t)
			path := filepath.Join(t.TempDir(), "schedule.json")
			store, err := NewScheduleStore(path)
			if err != nil {
				t.Fatal(err)
			}
			m.SetScheduleStore(store)
			if err := m.store.Save(&Session{ID: "ab12", FullID: fullID, Task: "a task", State: StateRunning}); err != nil {
				t.Fatal(err)
			}

			// Holding the manager lock stops the sender right after it lists the entry.
			m.mu.Lock()
			done := make(chan struct{})
			go func() { defer close(done); hold(m) }()
			defer func() { m.mu.Unlock(); <-done }()

			otWait(t, "the message to be listed", func() bool { return store.hasHeld(fullID) })
			saved, err := NewScheduleStore(path)
			if err != nil {
				t.Fatal(err)
			}
			for where, s := range map[string]*ScheduleStore{"listed": store, "saved": saved} {
				entries := s.List(SchedPending)
				if len(entries) != 1 {
					t.Fatalf("%s: %d entries, want 1", where, len(entries))
				}
				if e := entries[0]; e.RearmState != RearmStateWaitingInputBox || e.LastError == "" || e.HeldSince == nil {
					t.Errorf("%s: state %q, reason %q, held since %v; want all set", where, e.RearmState, e.LastError, e.HeldSince)
				}
			}
		})
	}
}
