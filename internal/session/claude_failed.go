// A claude-code run that exited non-zero is failed and stays failed. The line
// that says so can be missed (the daemon was down, or had just restarted, or no
// watcher was reading), so it is asked for again from what is left: the
// terminal, or this launch's output log.

package session

import (
	"os"
	"strings"

	"github.com/dmz006/datawatch/internal/secfile"
)

// launchLogTailBytes is how much of the end of this launch's output is read to
// find its exit line.
const launchLogTailBytes = 256 * 1024

// claudeExitStands reports a claude run recorded as ended by a non-zero exit.
// Nothing brings it back: what is left in its terminal is a shell, and a
// session brought back there would later read complete. A restart, which
// launches anew, clears the record.
func claudeExitStands(s *Session) bool {
	return s.BackendFamily == "claude-code" && s.State == StateFailed && s.FailureExitCode != 0
}

// endIfClaudeRunFailed ends fullID as failed if this launch's claude run is
// shown to have exited non-zero. It is asked where a session would otherwise go
// on, or be read as complete because its terminal closed. A terminal still
// showing an exit line decides; otherwise, once the agent is proven gone, the
// last exit line this launch wrote to its output log does. A terminal tmux no
// longer finds needs no further proof, since the caller would read it as
// complete: closing tmux's last session stops its server, which then cannot
// answer. With no failure shown it reports false and the caller goes on as
// before.
//
// A pi run is asked here too (endIfPiRunFailed).
func (m *Manager) endIfClaudeRunFailed(fullID string) bool {
	sess, ok := m.store.Get(fullID)
	if !ok {
		return false
	}
	snap := m.store.Snapshot(sess)
	if IsPiBackendFamily(snap.BackendFamily) {
		return m.endIfPiRunFailed(&snap)
	}
	if snap.BackendFamily != "claude-code" || snap.Subprocess || snap.TmuxSession == "" ||
		!liveForLaunch(snap.State) {
		return false
	}
	screen, read := m.launchScreen(snap.TmuxSession)
	if read {
		if lines := strings.Split(screen, "\n"); agentExitIndex(lines) >= 0 {
			status, failed := lastClaudeExitFailure(lines)
			return failed && m.endIfClaudeExitedNonZero(fullID, status)
		}
	}
	closed := !m.tmux.SessionExists(snap.TmuxSession)
	if !closed && !m.agentProvenGone(snap.TmuxSession) {
		return false
	}
	status, failed := lastClaudeExitFailure(m.launchLogLines(&snap))
	if !failed {
		return false
	}
	if closed {
		return m.endIfLaunchFailed(fullID) || m.endClaudeRunFailed(fullID, status)
	}
	return m.endIfClaudeExitedNonZero(fullID, status)
}

// launchLogLines returns the end of what this launch wrote to its output log,
// or nil when it cannot be read.
func (m *Manager) launchLogLines(snap *Session) []string {
	var data []byte
	if all, encrypted := m.encryptedLog(snap.LogFile); encrypted {
		if snap.LaunchLogStart < int64(len(all)) {
			data = all[snap.LaunchLogStart:]
		}
		if len(data) > launchLogTailBytes {
			data = data[len(data)-launchLogTailBytes:]
		}
	} else {
		st, err := os.Stat(snap.LogFile)
		if err != nil || st.Size() <= snap.LaunchLogStart {
			return nil
		}
		n := st.Size() - snap.LaunchLogStart
		if n > launchLogTailBytes {
			n = launchLogTailBytes
		}
		data = []byte(ReadOutputTail(snap.LogFile, n))
	}
	// A carriage return starts a new line too: the shell redraws with it.
	return strings.Split(strings.ReplaceAll(StripANSI(fullScreenEnd.Replace(string(data))), "\r", "\n"), "\n")
}

// Leaving the full screen ends what was drawn there: Claude Code's exit line follows with no newline,
// after character set codes StripANSI keeps.
var fullScreenEnd = strings.NewReplacer("\x1b[?1049l", "\n", "\x1b(B", "", "\x0f", "")

// encryptedLog returns the decrypted output log kept for logFile. The second
// result is false when there is none to read.
func (m *Manager) encryptedLog(logFile string) ([]byte, bool) {
	if m.encKey == nil {
		return nil, false
	}
	r, err := secfile.NewEncryptedLogReader(logFile+".enc", m.encKey)
	if err != nil {
		return nil, false
	}
	defer func() { _ = r.Close() }()
	data, err := r.ReadAll()
	if err != nil {
		return nil, false
	}
	return data, true
}
