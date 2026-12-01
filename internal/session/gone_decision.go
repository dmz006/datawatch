// What a session whose terminal or process has gone ended as is decided here.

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
		{(*Manager).endProofRunIfGone, (*Manager).folderProofRun},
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
	if snap.Subprocess || snap.BackendFamily != "claude-code" {
		return "", "", false
	}
	status, failed := lastClaudeExitFailure(m.launchLogLines(snap))
	return StateFailed, fmt.Sprintf("claude exited with status %d", status), failed && status != 0
}

func (m *Manager) folderProofRun(snap *Session) (State, string, bool) {
	if !proofRequired(snap) {
		return "", "", false
	}
	res, shown := m.ownResult(snap)
	state, reason := goneEnd(snap, res, shown)
	return state, reason, true
}
