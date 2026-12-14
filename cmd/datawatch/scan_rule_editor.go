package main

import (
	"fmt"
	"strings"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	scanpkg "github.com/dmz006/datawatch/internal/autonomous/scan"
)

// newRuleEditor takes askFn so that the text handed to the model can be read without a model.
func newRuleEditor(amgr *autonomouspkg.Manager, askFn func(string) (string, error)) func([]scanpkg.Finding, string) (string, error) {
	return func(findings []scanpkg.Finding, projectDir string) (string, error) {
		var lines []string
		for _, f := range findings {
			loc := f.File
			if f.Line > 0 {
				loc = fmt.Sprintf("%s:%d", f.File, f.Line)
			}
			lines = append(lines, fmt.Sprintf("[%s][%s] %s — %s", f.Severity, f.RuleID, loc, f.Message))
		}
		rulesFile := amgr.RulesFileFor(projectDir)
		prompt := fmt.Sprintf(`You are a senior engineer reviewing scan violations.
Project: %q
Violations:
%s

Propose additions or modifications to %s rules that would prevent these violations.
Return ONLY a unified diff or markdown code block showing the proposed %s changes.`, projectDir, strings.Join(lines, "\n"), rulesFile, rulesFile)
		return askFn(prompt)
	}
}
