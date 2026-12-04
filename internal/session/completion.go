// A run of some kinds is recorded complete only with proof: its launch's own
// result, an agent's report while it still runs, or a person's word.

package session

import (
	"fmt"
	"os"
	"strings"

	"github.com/dmz006/datawatch/internal/llm/backends/shell"
	"github.com/dmz006/datawatch/internal/session/runproof"
)

// proofRequired is the only list of the kinds that need proof.
func proofRequired(s *Session) bool {
	return IsPiBackendFamily(s.BackendFamily) || s.OneTimeShell != nil || s.ScriptShell || s.Subprocess
}

// takesReports reports a kind whose running agent may say it has finished. A
// shell command or script ends on its own result only.
func takesReports(s *Session) bool {
	return s.OneTimeShell == nil && !s.ScriptShell && !s.Subprocess
}

// verdictToken is in the result lines of a shell run that ends on them only.
func verdictToken(s *Session) string {
	switch {
	case s.OneTimeShell != nil:
		return s.OneTimeShell.Token
	case s.ScriptShell:
		return s.RunToken
	}
	return ""
}

// runResult is how a run says it ended. agent and exit are set where an agent's
// exit status says so.
type runResult struct {
	succeeded bool
	agent     string
	exit      int
}

// shellVerdict reads a shell run's own verdict in text. No other line counts,
// so nothing the command prints can end the session.
func shellVerdict(token, text string) (res runResult, shown bool) {
	if token == "" {
		return runResult{}, false
	}
	text = StripANSI(text)
	switch {
	case strings.Contains(text, shell.VerdictFailedLine(token)):
		return runResult{}, true
	case strings.Contains(text, shell.VerdictDoneLine(token)):
		return runResult{succeeded: true}, true
	}
	return runResult{}, false
}

// resultIn reads the result the launch of s printed in lines. Nothing else a
// run prints is one.
func resultIn(s *Session, lines []string) (runResult, bool) {
	switch {
	case s.OneTimeShell != nil || s.ScriptShell:
		return shellVerdict(verdictToken(s), strings.Join(lines, "\n"))
	case IsPiBackendFamily(s.BackendFamily):
		if status, shown := lastPiExit(s.RunToken, lines); shown {
			return runResult{succeeded: status == 0, agent: "pi", exit: status}, true
		}
	case s.BackendFamily == "claude-code":
		if i := agentExitIndex(lines); i >= 0 {
			status, failed := lastClaudeExitFailure(lines)
			return runResult{succeeded: !failed, agent: "claude", exit: status}, true
		}
	}
	return runResult{}, false
}

// ownResult is the result a run left behind: a subprocess's recorded status, or
// else the result line in this launch's output log.
func (m *Manager) ownResult(s *Session) (runResult, bool) {
	if s.Subprocess {
		status, read := readSubprocessRC(s)
		return runResult{succeeded: status == 0}, read
	}
	return resultIn(s, m.launchLogLines(s))
}

// proveComplete is asked before a live run is written or committed as complete.
// read is what the caller itself read; reported: an agent's report or signal.
func (m *Manager) proveComplete(sess *Session, read []string, reported bool) bool {
	snap := m.store.Snapshot(sess)
	if claimUnshown(&snap) {
		return snap.proof.Shown()
	}
	if !proofRequired(&snap) {
		return true
	}
	res, shown := m.ownResult(&snap)
	if !shown {
		res, shown = resultIn(&snap, read)
	}
	proof := runproof.FromResult(shown, res.succeeded)
	if !proof.Shown() && reported && takesReports(&snap) && snap.TmuxSession != "" {
		// Past a failure line, only a job still holding the terminal is running.
		if !shown || m.jobHoldsTerminal(snap.TmuxSession) {
			proof = runproof.FromRunningReport(m.tmux.SessionExists(snap.TmuxSession), m.shellIsBack(snap.TmuxSession))
		}
	}
	if !proof.Shown() {
		return false
	}
	m.store.writeFields(func() { sess.proof = proof })
	return true
}

// armRunResult marks a launch so only its own success line shows that it
// succeeded. It runs before the record is first written to its folder.
func armRunResult(sess *Session, backendObj interface{}) {
	sess.ScriptShell = false
	if sess.BackendFamily == "shell" && sess.OneShot && strings.TrimSpace(sess.Task) != "" {
		if b, ok := backendObj.(interface{ OneTimeShell() (string, bool) }); ok {
			_, interactive := b.OneTimeShell()
			sess.ScriptShell = !interactive
		}
	}
	if sess.RunToken == "" && (sess.ScriptShell || IsPiBackendFamily(sess.BackendFamily)) {
		sess.RunToken = newShellToken()
	}
}

// saveSessionFolder rewrites the folder's session.json where what proof needs
// changed after it was first written: a folder with no record is judged from it.
func (m *Manager) saveSessionFolder(tracker *Tracker) {
	if tracker == nil {
		return
	}
	if err := tracker.writeSessionJSON(); err != nil {
		m.journalf("[warn] save the session folder: %v\n", err)
	}
}

// shellIsBack reports that the pane's shell is shown to read the keyboard again.
func (m *Manager) shellIsBack(tmuxSession string) bool {
	shellPID, tty, procs, listed := m.paneProcesses(tmuxSession)
	return listed && shellReadsKeyboard(shellPID, tty, procs)
}

// OverrideState is a person setting a session's state; their word is the proof.
func (m *Manager) OverrideState(fullID string, newState State, by string) error {
	if sess, ok := m.findSession(fullID); ok && newState == StateComplete {
		proof := runproof.FromPerson(by)
		m.store.writeFields(func() { sess.proof = proof })
	}
	return m.SetState(fullID, newState)
}

func (m *Manager) findSession(id string) (*Session, bool) {
	if sess, ok := m.store.Get(id); ok {
		return sess, true
	}
	return m.store.GetByShortID(id)
}

// refusedNote is the end note of a record written complete with nothing behind it.
const refusedNote = "recorded failed: written complete with nothing showing that the run succeeded"

func unproven(s *Session) bool {
	return s.State == StateComplete && !s.proof.Shown() && (proofRequired(s) || claimUnshown(s))
}

// claimUnshown reports a task datawatch set out to type and has not seen
// arrive: whatever the screen prints, only a person can call that complete.
func claimUnshown(s *Session) bool {
	return s.BackendFamily == "claude-code" && s.DaemonDeliversTask && s.TaskDeliveryUnverified
}

// refuseUnproven is the last word on complete, however it was written.
func refuseUnproven(s *Session) bool {
	if !unproven(s) {
		return false
	}
	fmt.Fprintf(os.Stderr, "[warn] session %s: %s\n", s.FullID, refusedNote)
	s.State, s.EndNote = StateFailed, refusedNote
	return true
}

// goneEnd is how a run that needs proof ends once its terminal or process has
// gone. With no result it failed, whatever else it printed.
func goneEnd(s *Session, res runResult, shown bool) (State, string) {
	switch {
	case !shown && s.Subprocess:
		return StateFailed, "the process ended and left no exit status"
	case !shown:
		return StateFailed, "the run ended before it reported a result"
	case res.agent != "":
		state := StateFailed
		if res.succeeded {
			state = StateComplete
		}
		return state, fmt.Sprintf("%s exited with status %d", res.agent, res.exit)
	case res.succeeded:
		return StateComplete, "the command exited 0"
	}
	return StateFailed, "the command exited with an error"
}

// endProofRunIfGone reports true for any run that needs proof, and ends it on
// its own result: no route's fallback applies to it.
func (m *Manager) endProofRunIfGone(fullID string) bool { return m.endProofRun(fullID, false) }

func (m *Manager) endProofRun(fullID string, lost bool) bool {
	sess, ok := m.store.Get(fullID)
	if !ok {
		return false
	}
	snap := m.store.Snapshot(sess)
	if !proofRequired(&snap) {
		return false
	}
	if snap.State.IsTerminal() || m.settleVerdict(fullID) {
		return true
	}
	res, shown := m.ownResult(&snap)
	// A subprocess that still runs has not gone, whichever route asked.
	if !shown && snap.Subprocess && m.lifeFacts(&snap, nil).drivenSubprocess() {
		return true
	}
	if shown && !res.succeeded && res.agent != "" {
		m.endRunExitedNonZero(sess, res.agent, res.exit)
		return true
	}
	state, reason := goneEnd(&snap, res, shown)
	if !shown && snap.OneTimeShell != nil {
		reason = oneTimeUnreported(snap.OneTimeShell)
	}
	why := EndReason{Caller: "run-result", Reason: reason, TerminalLost: lost && !shown && snap.TmuxSession != ""}
	if m.endRun(fullID, state, nil, why) && why.TerminalLost {
		m.noteLostTerminal(sess, snap.State)
	}
	return true
}

// endRun ends a live run with the result read for it. It reports whether this
// call ended it.
func (m *Manager) endRun(fullID string, state State, read []string, why EndReason) bool {
	release, claimed := m.claimCompletion(fullID)
	if !claimed {
		return false
	}
	defer release()
	sess, ok := m.store.Get(fullID)
	if !ok {
		return false
	}
	old := m.store.Snapshot(sess).State
	if old.IsTerminal() || (state == StateComplete && !m.proveComplete(sess, read, false)) {
		return false
	}
	if state == StateComplete {
		m.commitOnCompletion(sess, NewProjectGit(sess.ProjectDir))
	}
	m.markEnded(sess, state, why)
	m.store.writeFields(func() { sess.ClaudeAlive = nil })
	_ = m.store.Save(sess)
	if state != StateComplete {
		m.releaseCommitGuard(sess.FullID, sess.ProjectDir)
	}
	m.recordEnd(sess, m.getTracker(sess.FullID), old, state, why)
	if m.onStateChange != nil {
		m.onStateChange(sess, old)
	}
	m.emitSessionEnd(sess)
	m.triggerSummarize(sess.FullID, 200)
	return true
}
