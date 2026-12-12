package autonomous

import (
	"reflect"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// 02-F032: the dormant-features read lists every shipped switch that is off.
func TestDormantListsTheSwitchesItMissed(t *testing.T) {
	missed := map[string]string{
		"supervisor_loop.wake.enabled":                   "off",
		"autonomous.enabled":                             "off",
		"autonomous.automation.merge_deploy_run_enabled": "off",
		"autonomous.automation.cleanup_mode":             "report",
		"autonomous.notify.webhook.enabled":              "off",
	}
	cfg := &config.Config{}
	before := &config.Config{}
	m := byKey(ListDormantFeatures(cfg, nil))
	for key, def := range missed {
		f, ok := m[key]
		if !ok {
			t.Errorf("%s not listed", key)
			continue
		}
		if f.Purpose == "" || f.Default != def || f.Current != def {
			t.Errorf("%s bad row %+v", key, f)
		}
	}
	if got := m[DormantKeyCleanupMode].State; got != DormantStateShadow {
		t.Errorf("cleanup_mode report state = %q, want shadow", got)
	}
	off := &config.Config{}
	off.Autonomous.Automation.CleanupMode = config.CleanupModeOff
	if f := byKey(ListDormantFeatures(off, nil))[DormantKeyCleanupMode]; f.Current != "off" || f.State != DormantStateOff {
		t.Errorf("cleanup_mode off row %+v", f)
	}
	if !reflect.DeepEqual(cfg, before) {
		t.Fatal("config changed")
	}

	on := &config.Config{}
	on.Autonomous.Enabled = true
	on.Autonomous.MergeDeployRunEnabled = true
	on.Autonomous.Notify.Webhook.Enabled = true
	on.Autonomous.Automation.CleanupMode = config.CleanupModeOn
	on.Autonomous.SupervisorLoop = config.SupervisorLoopConfig{"supervisor_loop.wake.enabled": true}
	got := byKey(ListDormantFeatures(on, nil))
	for key := range missed {
		if _, ok := got[key]; ok {
			t.Errorf("%s still listed after it was turned on", key)
		}
	}
}
