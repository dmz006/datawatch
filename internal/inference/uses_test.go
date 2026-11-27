package inference

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestAllowedUses_DefaultsByKind(t *testing.T) {
	all := []Use{UsePlan, UseTask, UseCheck}
	want := map[Kind][]Use{
		KindClaudeCode: all, KindPi: all, KindPiPrompt: all,
		KindOllama: {UseHelper},
	}
	for _, k := range AllKinds {
		got := LLM{Kind: k}.EffectiveUses()
		if !slices.Equal(got, want[k]) {
			t.Errorf("kind %s: uses = %v, want %v", k, got, want[k])
		}
	}
}

func TestCheckUse_EntryListAndBareKind(t *testing.T) {
	reg := NewRegistry()
	for _, l := range []*LLM{
		{Name: "local", Kind: KindOllama},
		{Name: "local-planner", Kind: KindOllama, Uses: []string{"plan"}},
		{Name: "claude-code", Kind: KindClaudeCode, Uses: []string{"plan"}},
		{Name: "coder", Kind: KindOpenCode},
	} {
		if err := reg.Add(l); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		ref   string
		use   Use
		allow bool
	}{
		{"local", UseHelper, true},
		{"local", UsePlan, false},
		{"local", UseTask, false},
		{"local", UseCheck, false},
		{"local-planner", UsePlan, true},
		{"local-planner", UseHelper, false},
		{"claude-code", UseTask, false}, // the entry's list beats the kind default
		{"coder", UseTask, false},
		{"opencode", UseTask, false}, // bare kind with no entry of that name
		{"pi-prompt", UseCheck, true},
		{"no-such-entry", UseTask, false},
		{"", UseTask, false},
	} {
		err := CheckUse(reg, c.ref, c.use)
		if (err == nil) != c.allow {
			t.Errorf("CheckUse(%q, %s) = %v, want allowed=%v", c.ref, c.use, err, c.allow)
		}
		if err != nil && !IsUseRefused(err) {
			t.Errorf("CheckUse(%q, %s): not recognised as a refusal: %v", c.ref, c.use, err)
		}
	}
	// Without a registry the kind default still applies.
	if CheckUse(nil, "ollama", UsePlan) == nil || CheckUse(nil, "claude-code", UsePlan) != nil {
		t.Error("nil registry must apply the kind defaults")
	}
}

func TestCheckUse_ReasonNamesEntryUseAndFix(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Add(&LLM{Name: "coder", Kind: KindOpenCode}); err != nil {
		t.Fatal(err)
	}
	err := CheckUse(reg, "coder", UseTask)
	if err == nil {
		t.Fatal("want a refusal")
	}
	for _, s := range []string{`"coder"`, "opencode", "task", "allowed uses are: nothing", "datawatch llm update coder --uses"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("reason %q does not name %q", err, s)
		}
	}
	// The refusal is still recognised after it crosses the loopback as text.
	if !IsUseRefused(errors.New(fmt.Sprintf("session start: 403 Forbidden — %s", err))) {
		t.Error("refusal not recognised from its text")
	}
	if IsUseRefused(errors.New("session start: max sessions")) {
		t.Error("an unrelated error was read as a refusal")
	}
}

func TestLLMValidate_Uses(t *testing.T) {
	ok := &LLM{Name: "a", Kind: KindOllama, Uses: []string{" Plan ", "helper", "plan"}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ok.Uses, []string{"plan", "helper"}) {
		t.Errorf("uses not normalised: %q", ok.Uses)
	}
	for _, bad := range [][]string{{"planning"}, {""}, {"none"}} {
		if err := (&LLM{Name: "a", Kind: KindOllama, Uses: bad}).Validate(); err == nil {
			t.Errorf("uses %q accepted", bad)
		}
	}
}
