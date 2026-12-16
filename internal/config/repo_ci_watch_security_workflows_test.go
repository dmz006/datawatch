package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Source: 02-design.md "Nothing in the pack names datawatch" (portability theme T04).
func TestRepoCIWatchSecurityWorkflowsShipEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg := DefaultConfig()
	for _, stage := range []string{"default", "saved and reloaded", "saved and reloaded twice"} {
		if got := cfg.Autonomous.Automation.RepoCIWatch.EffectiveSecurityWorkflows(); len(got) != 0 {
			t.Fatalf("%s: security_workflows = %v, want none", stage, got)
		}
		if err := Save(cfg, path); err != nil {
			t.Fatalf("%s: Save: %v", stage, err)
		}
		var err error
		if cfg, err = Load(path); err != nil {
			t.Fatalf("%s: Load: %v", stage, err)
		}
	}
}

// Source: 02-design.md "Nothing in the pack names datawatch"; a file without the key names none.
func TestRepoCIWatchSecurityWorkflowsUnsetFileNamesNone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("autonomous:\n  automation:\n    repo_ci_watch:\n      mode: shadow\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.Autonomous.Automation.RepoCIWatch.EffectiveSecurityWorkflows(); len(got) != 0 {
		t.Errorf("unset security_workflows = %v, want none", got)
	}
}

// TestRepoCIWatchSecurityWorkflowsExplicitListRoundTrip — an operator's
// explicit list, including an explicit empty list (= none), is kept exactly
// across a save and a reload.
func TestRepoCIWatchSecurityWorkflowsExplicitListRoundTrip(t *testing.T) {
	cases := map[string][]string{
		"explicit list":  {"CodeQL", "secret-scan"},
		"explicit empty": {},
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			cfg := DefaultConfig()
			cfg.Autonomous.Automation.RepoCIWatch.SecurityWorkflows = append([]string{}, want...)
			if err := Save(cfg, path); err != nil {
				t.Fatalf("Save: %v", err)
			}
			loaded, err := Load(path)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			got := loaded.Autonomous.Automation.RepoCIWatch.EffectiveSecurityWorkflows()
			if len(got) != len(want) || (len(want) > 0 && !slices.Equal(got, want)) {
				t.Errorf("reloaded = %v, want %v", got, want)
			}
			if len(want) == 0 && loaded.Autonomous.Automation.RepoCIWatch.SecurityWorkflows == nil {
				t.Errorf("explicit empty list reloaded as unset (nil); it must stay an explicit none")
			}
		})
	}
}
