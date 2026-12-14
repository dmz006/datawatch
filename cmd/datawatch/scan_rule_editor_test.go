// Source: docs/howto/scan-fix-loop.md: a rule proposal is written against the project's configured rules
// file, AGENT.md when none is set.
package main

import (
	"strings"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	scanpkg "github.com/dmz006/datawatch/internal/autonomous/scan"
	"github.com/dmz006/datawatch/internal/config"
)

// The model is a stand-in that records the prompt; a live proposal on a daemon covers the real one.
func TestRuleEditorRulesFileIsTheOneInThePrompt(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name   string
		legacy string
		global config.AutonomousRulesContextConfig
		want   string
	}{
		{name: "nothing set", want: "AGENT.md"},
		{name: "legacy key", legacy: "LEGACY.md", want: "LEGACY.md"},
		{name: "global", legacy: "LEGACY.md", global: config.AutonomousRulesContextConfig{RulesFile: "GLOBAL.md"}, want: "GLOBAL.md"},
		{name: "per project", global: config.AutonomousRulesContextConfig{RulesFile: "GLOBAL.md",
			Projects: []config.AutonomousRulesContextProject{{ProjectDir: dir, RulesFile: "PROJECT.md"}}}, want: "PROJECT.md"},
		{name: "another project's override", global: config.AutonomousRulesContextConfig{
			Projects: []config.AutonomousRulesContextProject{{ProjectDir: t.TempDir(), RulesFile: "OTHER.md"}}}, want: "AGENT.md"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			autonomouspkg.SetRulesContextConfig(c.global)
			t.Cleanup(func() { autonomouspkg.SetRulesContextConfig(config.AutonomousRulesContextConfig{}) })
			cfg := autonomouspkg.DefaultConfig()
			cfg.RulesFile = c.legacy
			m, err := autonomouspkg.NewManager(t.TempDir(), cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			var prompt string
			editor := newRuleEditor(m, func(p string) (string, error) {
				prompt = p
				return "diff", nil
			})
			out, err := editor([]scanpkg.Finding{{Severity: "high", RuleID: "r1", File: "a.go", Line: 3, Message: "leak"}}, dir)
			if err != nil || out != "diff" {
				t.Fatalf("out=%q err=%v, want the model's answer", out, err)
			}
			for _, line := range []string{
				"[high][r1] a.go:3 — leak",
				"Propose additions or modifications to " + c.want + " rules that would prevent these violations.",
				"showing the proposed " + c.want + " changes.",
			} {
				if !strings.Contains(prompt, line) {
					t.Errorf("prompt lacks %q:\n%s", line, prompt)
				}
			}
			if c.want != "AGENT.md" && strings.Contains(prompt, "AGENT.md") {
				t.Errorf("prompt still names AGENT.md:\n%s", prompt)
			}
		})
	}
}
