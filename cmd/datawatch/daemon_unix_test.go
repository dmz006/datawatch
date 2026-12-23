//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// TestRunningUnderSystemd is a regression test for an incident found live
// 2026-10-05: a PWA restart left the production daemon down for ~15
// minutes because daemonRestartFn unconditionally spawned selfRestart's
// detached respawn chain (orphaned outside systemd's tracking) instead of
// letting Restart=on-failure bring it back. daemonRestartFn now branches on
// this check first.
func TestRunningUnderSystemd(t *testing.T) {
	orig, had := os.LookupEnv("INVOCATION_ID")
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("INVOCATION_ID", orig)
		} else {
			_ = os.Unsetenv("INVOCATION_ID")
		}
	})

	_ = os.Unsetenv("INVOCATION_ID")
	if runningUnderSystemd() {
		t.Error("want false with INVOCATION_ID unset")
	}

	_ = os.Setenv("INVOCATION_ID", "deadbeefdeadbeefdeadbeefdeadbeef")
	if !runningUnderSystemd() {
		t.Error("want true with INVOCATION_ID set, matching how systemd marks every managed invocation")
	}
}

// Source: stored defect batch spec, "Secure mode: a requested restart can crash datawatch and leave it stopped": a secure-mode restart without systemd must not panic.
func TestRestartLogEncryptedConfigDoesNotPanic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.SaveSecure(config.DefaultConfig(), path, []byte("restart-test-password")); err != nil {
		t.Fatalf("write encrypted config: %v", err)
	}
	prev := cfgPath
	cfgPath = path
	t.Cleanup(func() { cfgPath = prev })
	if got := restartLogPath(); got != "" {
		t.Errorf("restartLogPath() = %q; want empty so the restart output goes to /dev/null", got)
	}
}

// Source: stored defect batch spec, "Secure mode: a requested restart can crash datawatch and leave it stopped": a readable config still names the restart log in the data dir.
func TestRestartLogPlainConfigNamesTheLog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg := config.DefaultConfig()
	cfg.DataDir = dir
	if err := config.Save(cfg, path); err != nil {
		t.Fatalf("write plain config: %v", err)
	}
	prev := cfgPath
	cfgPath = path
	t.Cleanup(func() { cfgPath = prev })
	want := filepath.Join(dir, "restart-attempt.log")
	if got := restartLogPath(); got != want {
		t.Errorf("restartLogPath() = %q; want %q", got, want)
	}
}

// Source: stored defect batch spec, "Secure mode: a requested restart can crash datawatch and leave it stopped": the respawned start must report an unreadable encrypted config, not panic.
func TestRestartLogRespawnEncryptedConfigDoesNotPanic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.SaveSecure(config.DefaultConfig(), path, []byte("restart-test-password")); err != nil {
		t.Fatalf("write encrypted config: %v", err)
	}
	prev := cfgPath
	cfgPath = path
	t.Cleanup(func() { cfgPath = prev })
	if err := daemonize(); err == nil {
		t.Error("daemonize() = nil; want an error naming the unreadable config")
	}
}
