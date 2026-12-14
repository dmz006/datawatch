// Source: docs/howto/scan-fix-loop.md and the rules_context settings: project override, then global, then
// the legacy rules_file key, then AGENT.md.
package autonomous

import (
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

func TestRulesFileForFollowsTheDaemonResolution(t *testing.T) {
	dir := t.TempDir()
	project := []config.AutonomousRulesContextProject{{ProjectDir: dir, RulesFile: "PROJECT.md"}}
	cases := []struct {
		name   string
		legacy string
		global config.AutonomousRulesContextConfig
		want   string
	}{
		{name: "nothing set", want: DefaultRulesFile},
		{name: "legacy key", legacy: "LEGACY.md", want: "LEGACY.md"},
		{name: "global over legacy", legacy: "LEGACY.md", global: config.AutonomousRulesContextConfig{RulesFile: "GLOBAL.md"}, want: "GLOBAL.md"},
		{name: "project over global", global: config.AutonomousRulesContextConfig{RulesFile: "GLOBAL.md", Projects: project}, want: "PROJECT.md"},
		{name: "invalid config", legacy: "LEGACY.md", global: config.AutonomousRulesContextConfig{DigestMode: "bogus"}, want: DefaultRulesFile},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			SetRulesContextConfig(c.global)
			t.Cleanup(func() { SetRulesContextConfig(config.AutonomousRulesContextConfig{}) })
			cfg := DefaultConfig()
			cfg.RulesFile = c.legacy
			m, err := NewManager(t.TempDir(), cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := m.RulesFileFor(dir); got != c.want {
				t.Errorf("RulesFileFor = %q, want %q", got, c.want)
			}
		})
	}
}
