package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const oldRulesWriteFile = `rtk:
  enabled: true
  write_rules_files: true
`

func writeOldRulesWriteFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(oldRulesWriteFile), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Source: operator decision 2026-12-13 removing rtk.write_rules_files; a config file with the old key still loads.
func TestRemovedRulesWriteKeyStillLoads(t *testing.T) {
	path := writeOldRulesWriteFile(t)
	for name, load := range map[string]func() (*Config, error){
		"Load":       func() (*Config, error) { return Load(path) },
		"LoadSecure": func() (*Config, error) { return LoadSecure(path, nil) },
	} {
		cfg, err := load()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !cfg.RTK.Enabled {
			t.Errorf("%s: the other rtk keys were not read", name)
		}
	}
}

// Source: operator decision 2026-12-13 removing rtk.write_rules_files; the next save drops the old key.
func TestRemovedRulesWriteKeyIsDroppedOnSave(t *testing.T) {
	path := writeOldRulesWriteFile(t)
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
	if strings.Contains(string(saved), "write_rules_files") {
		t.Error("the saved file still holds write_rules_files")
	}
}
