package session

import (
	"os"
	"strings"
)

// RestartOutcome says whether a restart or a lost terminal ended the session before its record had
// a result, and whether the worker had nevertheless already said it was done.
func (m *Manager) RestartOutcome(fullID string) (lost, reportedDone bool) {
	sess, ok := m.GetSession(fullID)
	if !ok {
		return false, false
	}
	snap := m.store.Snapshot(sess)
	if (!snap.LostInRestart && !snap.TerminalLost) || !snap.State.IsTerminal() {
		return false, false
	}
	return true, m.reportedDone(&snap)
}

func (m *Manager) reportedDone(snap *Session) bool {
	if claimUnshown(snap) {
		return false
	}
	if finishSignalOffered(snap) {
		if fi, err := os.Lstat(m.FinishSignalPath(snap)); err == nil && fi.Mode().IsRegular() {
			return true
		}
	}
	lines := m.launchLogLines(snap)
	res, shown := resultIn(snap, lines)
	if shown && res.succeeded {
		return true
	}
	// A line a run that needs proof merely printed is not its result.
	state, _ := GoneFinalState(strings.Join(lines, "\n"))
	return !shown && !proofRequired(snap) && state == StateComplete
}

// markCutOffByRestart saves a run that needs proof and was found gone at start
// with no result as lost to the restart, as the other gone sessions are.
func (m *Manager) markCutOffByRestart(sess *Session) {
	snap := m.store.Snapshot(sess)
	if snap.LostInRestart || snap.LaunchFailure != "" || !proofRequired(&snap) {
		return
	}
	if _, shown := m.ownResult(&snap); shown {
		return
	}
	m.store.Mutate(func() {
		sess.LostInRestart = true
		sess.EndNote += "; cut off by a daemon restart"
	})
	_ = m.store.Save(sess)
}
