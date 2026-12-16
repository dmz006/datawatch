package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// Source: docs/datawatch-definitions.md, "Rules and context": A project can override all four, and the older `autonomous.rules_file` and `autonomous.context_file` keys remain a fallback below the global values.
func TestSupervisorReadsTheProjectsOwnRulesFile(t *testing.T) {
	cases := map[string]struct {
		legacy, global, own, ownOtherFolder string
		want                                string
		found                               bool
	}{
		"nothing is set":                     {want: "AGENT.md", found: true},
		"the older key":                      {legacy: "LEGACY.md", want: "LEGACY.md", found: true},
		"the global value over the older":    {legacy: "LEGACY.md", global: "GLOBAL.md", want: "GLOBAL.md", found: true},
		"the project's own over both":        {legacy: "LEGACY.md", global: "GLOBAL.md", own: "OWN.md", want: "OWN.md", found: true},
		"another project's override":         {global: "GLOBAL.md", ownOtherFolder: "OWN.md", want: "GLOBAL.md", found: true},
		"a setting that is refused":          {global: "../outside.md", want: "AGENT.md", found: true},
		"a named file that is not there":     {own: "MISSING.md", want: "MISSING.md"},
		"a named file, the older key unused": {legacy: "LEGACY.md", own: "OWN.md", want: "OWN.md", found: true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for _, f := range []string{"AGENT.md", "LEGACY.md", "GLOBAL.md", "OWN.md"} {
				if err := os.WriteFile(filepath.Join(dir, f), []byte("rules of "+f), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cfg := config.DefaultConfig()
			cfg.Projects = map[string]config.ProjectConfigEntry{"demo": {Dir: dir}}
			cfg.Autonomous.RulesFile = c.legacy
			cfg.Autonomous.RulesContext = config.AutonomousRulesContextConfig{RulesFile: c.global}
			if c.own != "" {
				cfg.Autonomous.RulesContext.Projects = []config.AutonomousRulesContextProject{{ProjectDir: dir, RulesFile: c.own}}
			}
			if c.ownOtherFolder != "" {
				cfg.Autonomous.RulesContext.Projects = []config.AutonomousRulesContextProject{{ProjectDir: t.TempDir(), RulesFile: c.ownOtherFolder}}
			}
			src := supervisorRulesSource{cfg: cfg}
			text, found, err := src.ProjectRulesFile("demo")
			if err != nil || found != c.found || (found && text != "rules of "+c.want) {
				t.Errorf("read %q, found %v, %v; want %s, found %v", text, found, err, c.want, c.found)
			}
			if got, want := src.ProjectRulesFilePath("demo"), filepath.Join(dir, c.want); got != want {
				t.Errorf("path = %q, want %q", got, want)
			}
		})
	}
}

// Source: docs/datawatch-definitions.md, "Rules and context": the older `autonomous.rules_file` and `autonomous.context_file` keys remain a fallback below the global values.
func TestSupervisorRulesFileOfAProjectThatIsNotRegistered(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Autonomous.RulesFile = "LEGACY.md"
	src := supervisorRulesSource{cfg: cfg}
	if got := src.ProjectRulesFilePath("nobody"); got != "LEGACY.md" {
		t.Errorf("path = %q, want the name alone", got)
	}
	if text, found, err := src.ProjectRulesFile("nobody"); err == nil || found || text != "" {
		t.Errorf("read %q, found %v, %v; want an error", text, found, err)
	}
}
