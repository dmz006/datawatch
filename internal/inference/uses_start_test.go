package inference

import (
	"errors"
	"testing"
)

// A start that runs a shell runs no model; any other start needs the use on
// what the caller named and on what really runs.
func TestCheckStartUse(t *testing.T) {
	reg := NewRegistry()
	for _, l := range []*LLM{
		{Name: "claude-code", Kind: KindClaudeCode, Uses: []string{"check"}},
		{Name: "worker", Kind: KindClaudeCode, Uses: []string{"task"}},
		{Name: "ok-pi", Kind: KindPi},
	} {
		if err := reg.Add(l); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		chosen, launches string
		refused          bool
	}{
		{"", "shell", false},
		{"opencode", "shell", false},
		{"", "claude-code", true},
		{"", "opencode", true},
		{"claude-code", "claude-code", true},
		{"worker", "claude-code", false}, // the named entry of that kind decides
		{"worker", "opencode", true},     // it names one thing and runs another
		{"ok-pi", "claude-code", true},
		{"opencode", "claude-code", true},
		{"no-such-entry", "claude-code", true},
		{"", "ok-pi", false},
	} {
		err := CheckStartUse(reg, c.chosen, c.launches, UseTask)
		if (err != nil) != c.refused {
			t.Errorf("chosen=%q launches=%q: err=%v, want refused=%v", c.chosen, c.launches, err, c.refused)
		}
		var final interface{ NoRetry() bool }
		if err != nil && (!IsUseRefused(err) || !errors.As(err, &final)) {
			t.Errorf("chosen=%q launches=%q: not a final use refusal: %v", c.chosen, c.launches, err)
		}
	}
}
