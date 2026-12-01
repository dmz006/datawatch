// What a session whose terminal or process has gone ended as is decided here.
// final_state_guard_test.go fails on a route that goes round this file.

package session

import "fmt"

// goneEvidence is one thing a run leaves behind that says how it ended. A
// stored session and a folder with no record are judged by the same list.
type goneEvidence struct {
	endRecord   func(m *Manager, fullID string) bool
	judgeFolder func(m *Manager, snap *Session) (State, string, bool)
}

// A function, not a variable: the evidence leads back here through its callbacks.
func goneEvidences() []goneEvidence {
	return []goneEvidence{
		{(*Manager).endIfLaunchFailed, (*Manager).folderLaunchFailure},
		{(*Manager).endIfClaudeRunFailed, (*Manager).folderAgentExit},
		{(*Manager).endOneTimeShellIfGone, (*Manager).folderOneTimeShell},
	}
}

// endGone ends a stored session whose terminal or process has gone. unshown is
// how the calling route records one that left nothing saying how it ended.
func (m *Manager) endGone(fullID string, unshown func()) {
	for _, evidence := range goneEvidences() {
		if evidence.endRecord(m, fullID) {
			return
		}
	}
	// A person's kill, or another watcher's end, can land while a route waits.
	if sess, ok := m.store.Get(fullID); !ok || m.store.Snapshot(sess).State.IsTerminal() {
		return
	}
	unshown()
}

// judgeGoneFolder is endGone for a saved session folder with no record.
func (m *Manager) judgeGoneFolder(snap *Session, unshown func() (State, string)) (State, string) {
	for _, evidence := range goneEvidences() {
		if state, note, shown := evidence.judgeFolder(m, snap); shown {
			return state, note
		}
	}
	return unshown()
}

func (m *Manager) folderLaunchFailure(snap *Session) (State, string, bool) {
	return StateFailed, snap.LaunchFailure, snap.LaunchFailure != ""
}

func (m *Manager) folderAgentExit(snap *Session) (State, string, bool) {
	var agent string
	var read func([]string) (int, bool)
	switch {
	case snap.Subprocess:
		return "", "", false
	case snap.BackendFamily == "claude-code":
		agent, read = "claude", lastClaudeExitFailure
	case IsPiBackendFamily(snap.BackendFamily):
		agent, read = "pi", lastPiExitFailure
	default:
		return "", "", false
	}
	status, failed := read(m.launchLogLines(snap))
	return StateFailed, fmt.Sprintf("%s exited with status %d", agent, status), failed && status != 0
}

func (m *Manager) folderOneTimeShell(snap *Session) (State, string, bool) {
	rec := snap.OneTimeShell
	if rec == nil {
		return "", "", false
	}
	if state, found := oneTimeVerdict(rec, ReadOutputTail(snap.LogFile, oneTimeShellLogMax)); found {
		return state, oneTimeVerdictReason(state), true
	}
	return StateFailed, oneTimeUnreported(rec), true
}
