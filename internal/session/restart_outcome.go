package session

import "os"

// RestartOutcome says whether a restart ended the session before its record had
// a result, and whether the worker had nevertheless already said it was done.
func (m *Manager) RestartOutcome(fullID string) (lost, reportedDone bool) {
	sess, ok := m.GetSession(fullID)
	if !ok {
		return false, false
	}
	snap := m.store.Snapshot(sess)
	if !snap.LostInRestart || !snap.State.IsTerminal() {
		return false, false
	}
	if finishSignalOffered(&snap) {
		if fi, err := os.Lstat(m.FinishSignalPath(&snap)); err == nil && fi.Mode().IsRegular() {
			return true, true
		}
	}
	state, _ := GoneFinalState(ReadOutputTail(snap.LogFile, goneTailBytes))
	return true, state == StateComplete
}
