// The finish signal. A one-shot Claude Code or pi worker tells datawatch it
// believes it is finished by writing the file its pane environment names in
// DATAWATCH_FINISH_FILE. datawatch then ends the session the way it does on a
// read completion line, so whatever checks the work starts. The signal says
// nothing about whether the work is done. Reading the screen and the log for the
// completion line stays as the backup.
//
// A file needs no credential and no tool, works for every worker with a shell,
// and one written while the daemon is down is still there afterwards.

package session

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FinishSignalEnv names, in a worker's pane environment, the file it writes.
const FinishSignalEnv = "DATAWATCH_FINISH_FILE"

const (
	// finishSignalGrace is how long after the signal the session is ended when
	// no Stop event is recorded after it: the worker is still writing its last
	// message when it signals.
	finishSignalGrace = 30 * time.Second
	// finishSignalInterval is how often the daemon looks for signals.
	finishSignalInterval = 2 * time.Second
)

// finishSignalOffered reports whether sess is one that may signal: a one-shot
// Claude Code or pi worker in a pane.
func finishSignalOffered(sess *Session) bool {
	if !sess.OneShot || sess.TmuxSession == "" {
		return false
	}
	switch sess.BackendFamily {
	case "claude-code", "pi", "pi-prompt":
		return true
	}
	return false
}

// FinishSignalPath is the file sess writes to signal. It has a folder of its
// own under the session's folder.
func (m *Manager) FinishSignalPath(sess *Session) string {
	return finishSignalFile(m.dataDir, sess.FullID)
}

// armFinishSignal prepares one launch: it removes what an earlier launch of this
// record wrote and names the file in the pane environment. A failure only costs
// the signal; the completion line is still read.
func (m *Manager) armFinishSignal(sess *Session) {
	if m.dataDir == "" || !finishSignalOffered(sess) {
		return
	}
	path := m.FinishSignalPath(sess)
	if !filepath.IsAbs(path) {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		fmt.Printf("[warn] finish signal for %s: %v\n", sess.ID, err)
		return
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		fmt.Printf("[warn] finish signal for %s: %v\n", sess.ID, err)
		return
	}
	if err := m.SetPaneEnv(sess.TmuxSession, map[string]string{FinishSignalEnv: path}); err != nil {
		fmt.Printf("[warn] finish signal for %s: %v\n", sess.ID, err)
	}
}

// finishSignalAt returns when a live session signalled.
func (m *Manager) finishSignalAt(sess *Session) (time.Time, bool) {
	if m.dataDir == "" || !finishSignalOffered(sess) {
		return time.Time{}, false
	}
	if sess.State != StateRunning && sess.State != StateWaitingInput {
		return time.Time{}, false
	}
	fi, err := os.Lstat(m.FinishSignalPath(sess))
	if err != nil || !fi.Mode().IsRegular() {
		return time.Time{}, false
	}
	return fi.ModTime(), true
}

// FinishSignalled reports whether a live session has signalled and is about to
// be ended. Whoever watches it for being stuck leaves it alone: it is not. id is
// a full or short session ID: a task names its worker by the short one.
func (m *Manager) FinishSignalled(id string) bool {
	sess, ok := m.GetSession(id)
	if !ok {
		return false
	}
	_, signalled := m.finishSignalAt(sess)
	return signalled
}

// finishSignalText is the one-line summary the worker wrote, or "".
func (m *Manager) finishSignalText(sess *Session) string {
	if m.dataDir == "" || !finishSignalOffered(sess) {
		return ""
	}
	path := m.FinishSignalPath(sess)
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(path) // #nosec G304 -- a fixed name under the daemon's data folder
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return ""
	}
	text := strings.Join(strings.Fields(StripANSI(string(data))), " ")
	if strings.HasPrefix(text, "<") {
		return "" // the instruction's placeholder, copied as written
	}
	return truncateRune(text, completionSummaryMaxLen)
}

// claimCompletion lets one finisher at a time end a session. The signal, the
// completion line and the pane's exit can all arrive together, and the commit
// runs before the state changes. A caller that gets the claim calls release when
// the new state is saved, and checks the state only while it holds the claim.
func (m *Manager) claimCompletion(fullID string) (release func(), ok bool) {
	if _, busy := m.completing.LoadOrStore(fullID, struct{}{}); busy {
		return func() {}, false
	}
	return func() { m.completing.Delete(fullID) }, true
}

// ApplyFinishSignals ends the sessions whose signal is due: a Stop event was
// recorded after it, or the grace has passed. A Stop event is Claude Code's Stop
// hook, or the one the daemon records itself when it reads any session as
// waiting for input. A Stop alone ends nothing here. Returns the full IDs it
// ended.
func (m *Manager) ApplyFinishSignals() []string {
	var ended []string
	for _, sess := range m.store.List() {
		at, ok := m.finishSignalAt(sess)
		if !ok {
			continue
		}
		m.mu.Lock()
		stopAt, stopped := m.hookStopAt[sess.FullID]
		m.mu.Unlock()
		why := "finish signal: a stop was recorded after it"
		if !stopped || stopAt.Before(at) {
			if m.now().Sub(at) < finishSignalGrace {
				continue
			}
			why = "finish signal"
		}
		if m.finishOnSignal(sess, why) {
			ended = append(ended, sess.FullID)
		}
	}
	return ended
}

// finishOnSignal ends one signalled session through the normal completion path.
func (m *Manager) finishOnSignal(sess *Session, reason string) bool {
	// With its terminal gone, a run that needs proof ends on its own result.
	if snap := m.store.Snapshot(sess); proofRequired(&snap) && isLive(snap.State) &&
		m.terminalProvenGone(snap.TmuxSession) {
		m.endGone(sess.FullID, false, func() {})
		return m.store.Snapshot(sess).State.IsTerminal()
	}
	release, ok := m.claimCompletion(sess.FullID)
	if !ok {
		return false
	}
	defer release()
	if _, still := m.finishSignalAt(sess); !still {
		return false
	}
	// A launch proven failed never got the task, and a claude run that exited
	// non-zero is failed, whatever was written.
	if m.endIfLaunchFailed(sess.FullID) || m.endIfClaudeRunFailed(sess.FullID) {
		return false
	}
	if !m.proveComplete(sess, nil, true) {
		return false
	}
	oldState := sess.State
	why := EndReason{Caller: "session.finish-signal", Reason: reason}
	// A task-owned pane is closed by its executor, which still reads it.
	adHoc := sess.PRDID == ""
	m.commitOnCompletion(sess, NewProjectGit(sess.ProjectDir))
	if adHoc {
		m.pushUnpushedBeforeTeardown(sess)
	}
	m.markEnded(sess, StateComplete, why)
	_ = m.store.Save(sess)
	m.releaseCommitGuard(sess.FullID, sess.ProjectDir)
	m.recordEnd(sess, m.getTracker(sess.FullID), oldState, StateComplete, why)
	if m.onStateChange != nil {
		m.onStateChange(sess, oldState)
	}
	m.emitSessionEnd(sess)
	m.triggerSummarize(sess.FullID, 200)
	if adHoc {
		m.killTmuxSessionFor(sess.FullID, reason)
		removeOneShotScratch(sess.TmuxSession)
	}
	return true
}

// watchFinishSignals applies due signals until ctx is done. Each pass runs on
// its own, so one slow commit does not hold up another session's.
func (m *Manager) watchFinishSignals(ctx context.Context) {
	tick := time.NewTicker(finishSignalInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			go m.ApplyFinishSignals()
		}
	}
}
