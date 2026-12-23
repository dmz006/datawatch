//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// runningUnderSystemd reports whether this process was launched by systemd —
// INVOCATION_ID is set for every systemd-managed unit invocation regardless
// of Type=. daemonRestartFn (main.go) uses this to let systemd's own
// Restart= policy bring the service back up instead of spawning
// selfRestart's detached shell chain, which orphans the new process outside
// systemd's tracking. Found live 2026-10-05: a clean os.Exit(0) left
// systemd believing the service was intentionally stopped
// (Restart=on-failure only fires on a non-zero exit), and the daemon stayed
// down with no automatic recovery and no diagnostic trail — the respawn
// shell's own stdout/stderr were discarded to /dev/null (see restartLogPath
// below, which replaced that).
func runningUnderSystemd() bool {
	return os.Getenv("INVOCATION_ID") != ""
}

// restartLogPath is where selfRestart's detached shell redirects its own
// stdout/stderr, instead of /dev/null, so a failure in the respawn chain
// (e.g. daemonize() refusing to start because of a stale PID file) leaves a
// trace an operator can actually read afterward.
func restartLogPath() string {
	cfg, err := loadConfig()
	if err != nil {
		return ""
	}
	return filepath.Join(expandHome(cfg.DataDir), "restart-attempt.log")
}

// selfRestart spawns a detached shell that waits for pid to exit then calls
// "datawatch start" so the new binary comes up without requiring a service
// manager or manual intervention. Runs in a new session (Setsid) so it
// survives the parent process exit. The TLS listener's O_CLOEXEC fd is
// closed automatically on exec, avoiding the headless-daemon issue.
//
// Only used when NOT running under systemd (see runningUnderSystemd) — a
// systemd-managed instance lets Restart= handle this instead.
func selfRestart(exe string, pid int) {
	script := fmt.Sprintf(
		`while kill -0 %d 2>/dev/null; do sleep 0.2; done; %s start`,
		pid, exe,
	)
	devnull, _ := os.Open(os.DevNull)
	logFile, err := os.OpenFile(restartLogPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		logFile = devnull
	}
	cmd := exec.Command("sh", "-c", script) // #nosec G204 -- exe from os.Executable()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin = devnull
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	_ = cmd.Start()
}

// daemonize re-invokes the current binary with --foreground appended, detaches
// it from the terminal (new session via Setsid), and writes its PID to
// ~/.datawatch/daemon.pid.
func daemonize() error {
	cfg, err := loadConfig()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	dataDir := expandHome(cfg.DataDir)
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}

	logPath := filepath.Join(dataDir, "daemon.log")
	pidPath := filepath.Join(dataDir, "daemon.pid")

	// Check for already-running instance before spawning a child.
	if data, err := os.ReadFile(pidPath); err == nil {
		var existingPID int
		if _, scanErr := fmt.Sscanf(strings.TrimSpace(string(data)), "%d", &existingPID); scanErr == nil && existingPID > 0 {
			if proc, findErr := os.FindProcess(existingPID); findErr == nil {
				if signalErr := proc.Signal(syscall.Signal(0)); signalErr == nil {
					return fmt.Errorf("datawatch is already running (PID %d). Use 'datawatch stop' to stop it first", existingPID)
				}
			}
		}
		// Stale PID file — clean up
		_ = os.Remove(pidPath)
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable: %w", err)
	}

	args := appendForegroundFlag(os.Args[1:])

	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("open log file: %w", err)
	}

	child := exec.Command(exe, args...) // #nosec G702 -- argv-list, not shell; exe from os.Executable()
	child.Stdout = logFile
	child.Stderr = logFile
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := child.Start(); err != nil {
		_ = logFile.Close()
		return fmt.Errorf("start daemon: %w", err)
	}
	_ = logFile.Close()

	if err := os.WriteFile(pidPath, []byte(fmt.Sprintf("%d\n", child.Process.Pid)), 0644); err != nil {
		fmt.Printf("[warn] could not write PID file: %v\n", err)
	}

	fmt.Printf("datawatch daemon started (PID %d)\n", child.Process.Pid)
	fmt.Printf("Logs: tail -f %s\n", logPath)
	return nil
}
