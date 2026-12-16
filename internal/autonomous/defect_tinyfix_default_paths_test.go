package autonomous

import (
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// Source: docs/howto/automata-defect-queue.md, "How the tiny-fix lane works": A change touching a listed path is never a tiny fix; by default the list holds only cmd/**.
func TestDefectTinyFixOperatorVisiblePathsComeFromTheListInForce(t *testing.T) {
	open := config.DefectQueueConfig{TinyFix: config.DefectQueueTinyFix{AllowedPathGlobs: []string{"**"}}}
	set := config.DefectQueueConfig{TinyFix: config.DefectQueueTinyFix{AllowedPathGlobs: []string{"**"},
		OperatorVisiblePathGlobs: []string{"internal/server/web/**", "cmd/**", "internal/server/api.go"}}}
	for _, c := range []struct {
		name    string
		cfg     config.DefectQueueConfig
		file    string
		visible bool
	}{
		{"shipped, api file", open, "internal/server/api.go", false},
		{"shipped, web file", open, "internal/server/web/app.js", false},
		{"shipped, command", open, "cmd/tool/main.go", true},
		{"set, api file", set, "internal/server/api.go", true},
		{"set, web file", set, "internal/server/web/app.js", true},
		{"set, command", set, "cmd/tool/main.go", true},
	} {
		change := TinyFixChange{Files: []string{c.file}, Kind: config.DefectKindLintTweak}
		got := ClassifyTinyFix(change, c.cfg, "p")
		if got.Eligible == c.visible {
			t.Errorf("%s: classify eligible=%v (%s)", c.name, got.Eligible, got.Reason)
		}
		if re := CheckOperatorVisible([]string{c.file}, c.cfg, "p"); re.Refused != c.visible {
			t.Errorf("%s: re-check refused=%v (%s)", c.name, re.Refused, re.Reason)
		}
	}
}
