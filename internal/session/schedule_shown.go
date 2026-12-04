// A schedule that starts a session is finished with once the session exists:
// it is stored as done, and re-arming, chains and clean-up rest on that. Shown
// to anyone, "done" would read as the command having succeeded, so every
// surface shows such a schedule as started, with the session it started and
// that session's own result.

package session

// startedSessionID is the session a start schedule last started, or "".
func startedSessionID(sc *ScheduledCommand) string {
	if sc.ActiveSpawnID != "" {
		return sc.ActiveSpawnID
	}
	for i := len(sc.FireHistory) - 1; i >= 0; i-- {
		if f := sc.FireHistory[i]; f.Result == "spawned" && f.SessionID != "" {
			return f.SessionID
		}
	}
	if sc.Type == SchedTypeNewSession {
		return sc.SessionID
	}
	return ""
}

// startedSessionNote says what the session's state alone does not: that its
// command did not run, or reported nothing.
func startedSessionNote(s Session) string {
	r := s.OneTimeShell
	switch {
	case r == nil || r.ReportedAt != nil:
		return ""
	case r.TypedAt != nil && s.State.IsTerminal():
		return "the command reported no result"
	case r.TypedAt != nil:
		return ""
	case r.Held != "" && r.TypingAt != nil:
		return "command not seen to run: " + r.Held
	case r.Held != "":
		return "command not run: " + r.Held
	case s.State.IsTerminal():
		return "command not run"
	default:
		return "command not typed yet"
	}
}

// ShownSchedules is entries as every surface shows them. A start schedule is
// returned as a copy; the stored entries are not changed.
func ShownSchedules(entries []*ScheduledCommand, lookup func(fullID string) (Session, bool)) []*ScheduledCommand {
	out := make([]*ScheduledCommand, len(entries))
	for i, sc := range entries {
		out[i] = sc
		if sc.Type != SchedTypeSpawn && sc.Type != SchedTypeNewSession {
			continue
		}
		c := *sc
		out[i] = &c
		if c.State == SchedDone {
			c.State = SchedShownStarted
		}
		id := startedSessionID(sc)
		if id == "" {
			continue
		}
		c.StartedSessionID = id
		if s, ok := lookup(id); ok {
			c.StartedSessionState, c.StartedSessionNote = string(s.State), startedSessionNote(s)
		} else {
			c.StartedSessionState, c.StartedSessionNote = "unknown", "datawatch has no record of that session"
		}
	}
	return out
}

// ShownSchedules is ShownSchedules with this daemon's sessions. It also names
// a task another terminal tool never took, whatever its session now reads.
func (m *Manager) ShownSchedules(entries []*ScheduledCommand) []*ScheduledCommand {
	if m == nil {
		return ShownSchedules(entries, func(string) (Session, bool) { return Session{}, false })
	}
	out := ShownSchedules(entries, func(id string) (Session, bool) {
		sess, ok := m.GetSessionOrArchived(id)
		if !ok {
			return Session{}, false
		}
		return m.store.Snapshot(sess), true
	})
	for _, sc := range out {
		if sc.StartedSessionID != "" && sc.StartedSessionNote == "" {
			sc.StartedSessionNote = m.schedStore.heldTaskNote(sc.StartedSessionID)
		}
	}
	return out
}

// heldTaskNote says what a held task that was never typed from its entry
// leaves unsaid about fullID. A one-time shell is told apart by its own record.
func (s *ScheduleStore) heldTaskNote(fullID string) string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sc := range s.entries {
		if sc.HeldSource == heldTaskSource && sc.SessionID == fullID && sc.State != SchedDone {
			if sc.NotTypedAgain {
				return "its task was not shown to have arrived (see the held schedule of that session)"
			}
			return "its task was never typed (see the held schedule of that session)"
		}
	}
	return ""
}
