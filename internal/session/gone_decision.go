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
func goneEvidences(lost bool) []goneEvidence {
	proofRun := func(m *Manager, fullID string) bool { return m.endProofRun(fullID, lost) }
	return []goneEvidence{
		{(*Manager).endIfLaunchFailed, (*Manager).folderLaunchFailure},
		{(*Manager).endIfClaudeRunFailed, (*Manager).folderAgentExit},
		{proofRun, (*Manager).folderProofRun},
	}
}

// endGone ends a stored session whose terminal or process has gone. lost: the
// route watched its terminal go. unshown records one that left nothing saying how it ended.
func (m *Manager) endGone(fullID string, lost bool, unshown func()) {
	for _, evidence := range goneEvidences(lost) {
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

// endVanished ends a run whose terminal went and left nothing saying how it
// ended. It reads complete only where the run itself showed it was done.
func (m *Manager) endVanished(sess *Session, projGit *ProjectGit, caller, when string) {
	snap := m.store.Snapshot(sess)
	done := m.reportedDone(&snap)
	// Committed before the end is saved, so nothing reads the end while the work is uncommitted.
	m.commitOnCompletion(sess, projGit)
	state, reason := StateFailed, "terminal gone "+when+", before the run showed it was done"
	if done {
		state, reason = StateComplete, "terminal gone "+when+", after the run showed it was done"
	}
	m.markEnded(sess, state, EndReason{Caller: caller, Reason: reason, TerminalLost: !done})
	m.store.Mutate(func() { sess.ClaudeAlive = nil })
	_ = m.store.Save(sess)
	if !done {
		m.noteLostTerminal(sess, snap.State)
	}
}

// judgeGoneFolder is endGone for a saved session folder with no record.
func (m *Manager) judgeGoneFolder(snap *Session, unshown func() (State, string)) (State, string) {
	for _, evidence := range goneEvidences(false) {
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
