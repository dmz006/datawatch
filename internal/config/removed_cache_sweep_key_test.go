package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const oldCacheSweepFile = `autonomous:
  automation:
    cleanup_mode: report
    cleanup_shared_cache_sweep: true
`

func writeOldCacheSweepFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(oldCacheSweepFile), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Source: operator decision 2026-12-13 removing the cache sweep setting; a config file with the old key still loads.
func TestRemovedCacheSweepKeyStillLoads(t *testing.T) {
	path := writeOldCacheSweepFile(t)
	for name, load := range map[string]func() (*Config, error){
		"Load":       func() (*Config, error) { return Load(path) },
		"LoadSecure": func() (*Config, error) { return LoadSecure(path, nil) },
	} {
		cfg, err := load()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := cfg.Autonomous.Automation.CleanupMode; got != "report" {
			t.Errorf("%s: cleanup_mode = %q, want report", name, got)
		}
	}
}

// Source: operator decision 2026-12-13 removing the cache sweep setting; the next save drops the old key.
func TestRemovedCacheSweepKeyIsDroppedOnSave(t *testing.T) {
	path := writeOldCacheSweepFile(t)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(cfg, path); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "cleanup_shared_cache_sweep") {
		t.Error("the saved file still holds cleanup_shared_cache_sweep")
	}
	if !strings.Contains(string(saved), "cleanup_mode: report") {
		t.Error("the saved file lost cleanup_mode")
	}
}
