package server

import (
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
)

// docs/datawatch-definitions.md "Dormant feature", "The read lists, for each one, its key":
// the key must be one the config patch accepts, or the operator cannot switch it on.
func TestDormantFeatureKeysAreAcceptedByConfigPatch(t *testing.T) {
	allDormant := func() *config.Config {
		cfg := &config.Config{}
		cfg.Autonomous.Automation.MergePendingMode = config.MergePendingModeOff
		cfg.Autonomous.Automation.CleanupMode = config.CleanupModeOff
		cfg.Autonomous.SupervisorLoop = config.SupervisorLoopConfig{
			"supervisor_loop.run_merge_until_conflict.enabled": false,
		}
		return cfg
	}
	modes := map[string]string{
		autonomous.DormantKeyMergePending: config.MergePendingModeOn,
		autonomous.DormantKeyCleanupMode:  config.CleanupModeOn,
	}
	rows := autonomous.List(allDormant())
	if len(rows) != 13 {
		t.Fatalf("listed %d settings, want all 13: %+v", len(rows), rows)
	}
	for _, row := range rows {
		var v interface{} = true
		if mode, ok := modes[row.Key]; ok {
			v = mode
		}
		cfg := allDormant()
		patch := map[string]interface{}{row.Key: v}
		// supervisor_loop keys are checked by their own validator.
		if err := validateSupervisorLoopPatch(cfg.Autonomous.SupervisorLoop, patch); err != nil {
			t.Errorf("%s: %v", row.Key, err)
		}
		skipped, unknown := applyConfigPatchReport(cfg, patch)
		if len(skipped) != 0 || len(unknown) != 0 {
			t.Errorf("%s: not stored, skipped=%v unknown=%v", row.Key, skipped, unknown)
		}
		for _, after := range autonomous.List(cfg) {
			if after.Key == row.Key {
				t.Errorf("%s: still listed as %s after it was patched to %v", row.Key, after.Current, v)
			}
		}
	}
}
