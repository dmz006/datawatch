// A pi launch exits its shell with pi's status, so the terminal can close before
// any watcher reads the exit line: this launch's output log is asked for it.

package session

import (
	"slices"
	"strings"

	"github.com/dmz006/datawatch/internal/llm"
)

// The wrapper's other exit lines. pi-prompt prints the two failures without a
// status of pi's own and exits 1.
var (
	piDoneLines     = []string{"DATAWATCH_COMPLETE: pi session ended", "DATAWATCH_COMPLETE: pi done"}
	piPlainFailures = []string{
		piFailureMarker + " pi produced no output",
		piFailureMarker + " could not create scratch file for pi output capture",
	}
)

// isPiDoneLine reports a launch's own success line, of this run or any other.
func isPiDoneLine(l string) bool {
	l = strings.TrimSpace(StripANSI(l))
	return slices.ContainsFunc(piDoneLines, func(done string) bool {
		return l == done || strings.HasPrefix(l, done+" [run ")
	})
}

// lastPiExit is the status of the last pi exit line in lines. Only a whole line
// counts, and a success line only with this run's mark: pi can print the rest.
func lastPiExit(runToken string, lines []string) (status int, shown bool) {
	mark := llm.RunMark(runToken)
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		for _, done := range piDoneLines {
			if l == done+mark {
				return 0, true
			}
		}
		for _, failed := range piPlainFailures {
			if l == failed {
				return 1, true
			}
		}
		if isRealFailureLine(l) {
			return parsePiFailureExit(l)
		}
	}
	return 0, false
}

// piResultAllows reports whether a printed completion line may end sess. For pi
// the launch's own result wins over anything printed before it.
func (m *Manager) piResultAllows(sess *Session, line string) bool {
	snap := m.store.Snapshot(sess)
	if !IsPiBackendFamily(snap.BackendFamily) || snap.Subprocess || snap.TmuxSession == "" {
		return true
	}
	if m.jobHoldsTerminal(snap.TmuxSession) {
		// Interactive pi stays open after a worker's report; pi-prompt returns.
		return snap.BackendFamily == "pi" && !isPiDoneLine(line)
	}
	status, shown := lastPiExit(snap.RunToken, m.launchLogLines(&snap))
	return !shown || status == 0
}

// jobHoldsTerminal reports that something other than the pane's shell is shown
// to be in the foreground. What cannot be read shows nothing.
func (m *Manager) jobHoldsTerminal(tmuxSession string) bool {
	shellPID, tty, procs, listed := m.paneProcesses(tmuxSession)
	if !listed {
		return false
	}
	shell, found := paneShellRow(shellPID, tty, procs)
	return found && shell.tpgid > 0 && shell.tpgid != shell.pgid
}

// stalledPiPrompt reports a pi-prompt session marked stalled. The log monitor's
// terminal check would not complete it, so it does not ask for its failure.
func (m *Manager) stalledPiPrompt(fullID string) bool {
	sess, ok := m.store.Get(fullID)
	if !ok {
		return false
	}
	snap := m.store.Snapshot(sess)
	return snap.BackendFamily == "pi-prompt" && snap.State == StateStalled
}

// endIfPiRunFailed ends snap's session as failed if its terminal is closed and
// this launch's output log ends in a failure line. An open terminal is left to
// the pane watcher. With no failure shown it reports false and the caller goes
// on as before. As for any failed run, nothing is committed.
func (m *Manager) endIfPiRunFailed(snap *Session) bool {
	if snap.Subprocess || snap.TmuxSession == "" || !liveForLaunch(snap.State) ||
		m.tmux.SessionExists(snap.TmuxSession) {
		return false
	}
	status, shown := lastPiExit(snap.RunToken, m.launchLogLines(snap))
	if !shown || status == 0 {
		return false
	}
	sess, ok := m.store.Get(snap.FullID)
	return ok && m.endRunExitedNonZero(sess, "pi", status)
}
