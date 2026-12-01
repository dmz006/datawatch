// A one-time shell is an interactive shell datawatch started to run one
// command. The line it types there runs the command in a child shell and
// prints a verdict line that only this run can print.

package shell

import (
	"errors"
	"fmt"
	"strings"

	"github.com/dmz006/datawatch/internal/llm"
)

// OneTimeShell reports whether a start of this backend opens an interactive
// shell, and which shell that is. A configured script gets its task in the
// launch command instead.
func (b *Backend) OneTimeShell() (string, bool) {
	if b.scriptPath != "" && !isShellBinary(b.scriptPath) {
		return "", false
	}
	return b.resolveShell(), true
}

const (
	oneTimeDone   = "DATAWATCH_COMPLETE: shell done"
	oneTimeFailed = FailedLine
)

// VerdictDoneLine is printed when the command exits 0.
func VerdictDoneLine(token string) string { return oneTimeDone + " [run " + token + "]" }

// VerdictFailedLine is printed when the command exits with an error.
func VerdictFailedLine(token string) string { return oneTimeFailed + " [run " + token + "]" }

// OneTimeLine is the line typed into a one-time shell to run task. The command
// runs in a child shell, so the verdict is its exit status whatever it holds.
// Each marker is split before its colon, so the typed line holds neither
// verdict. A task that cannot be typed as it is (control characters, other
// than plain ASCII, or too long) is read from a file, which the line removes.
func OneTimeLine(shellPath, projectDir, tmuxSession, task, token string) (line, taskFile string, err error) {
	if strings.ContainsRune(task, 0) {
		return "", "", errors.New("the command holds a NUL character")
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	verdict := fmt.Sprintf("&& echo 'DATAWATCH_COMPLETE'': shell done [run %s]' || echo 'DATAWATCH_FAILED'': shell script failed [run %s]'", token, token)
	typed := !strings.ContainsFunc(task, func(r rune) bool { return r < 0x20 || r > 0x7e })
	if typed {
		line = fmt.Sprintf("%s -c -- %s %s", quote(shellPath), quote(task), verdict)
		if len(line) <= llm.MaxSendKeysCommand {
			return line, "", nil
		}
	}
	taskFile, err = writeTaskFile(projectDir, tmuxSession, task)
	if err != nil {
		return "", "", err
	}
	// The file goes after the verdict, so rm cannot change it.
	line = fmt.Sprintf("%s -c -- \"$(cat %s)\" %s; rm -f %s", quote(shellPath), quote(taskFile), verdict, quote(taskFile))
	if len(line) > llm.MaxSendKeysCommand {
		return "", "", fmt.Errorf("the line to type is %d bytes", len(line))
	}
	return line, taskFile, nil
}

// RecordTyped tells the command recorder that a one-time line was typed.
func RecordTyped(session, line, taskFile string) {
	emitRecord(CommandRecord{Session: session, Command: line, Start: recordNow(), TaskFile: taskFile})
}
