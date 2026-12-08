//go:build unix

package runner

import (
	"os/exec"
	"syscall"
)

// ownProcessGroup lets a timeout stop everything cmd started.
// The returned function stops whatever the command left running.
func ownProcessGroup(cmd *exec.Cmd) func() {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	kill := func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // end-reason-ok: stops a check command's own process group, not a session
	}
	cmd.Cancel = kill
	return func() { _ = kill() }
}
