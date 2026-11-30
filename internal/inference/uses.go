// Allowed uses: what automated work a model entry may be picked for. Every
// place the daemon picks a model for automated work asks CheckUse, and a session
// start from a schedule, a pipeline or an agent asks CheckStartUse. Neither
// limits a session an operator starts themselves, or an operator's own ask.

package inference

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Use is one kind of automated work.
type Use string

const (
	// UsePlan is planning: breaking a request into stories and tasks.
	UsePlan Use = "plan"
	// UseTask is doing a task.
	UseTask Use = "task"
	// UseCheck is checking work: verifiers, judges and graders.
	UseCheck Use = "check"
	// UseHelper is a helper job: session summaries.
	UseHelper Use = "helper"
)

// DefaultUses is what an entry of kind k may do when its list is empty. A kind
// not named here has not been approved for automated work and gets nothing.
func DefaultUses(k Kind) []Use {
	switch k {
	case KindClaudeCode, KindPi, KindPiPrompt:
		return []Use{UsePlan, UseTask, UseCheck}
	case KindOllama:
		return []Use{UseHelper}
	}
	return nil
}

// EffectiveUses is the list the entry is held to: its own list when it has
// one, else the default for its kind.
func (l LLM) EffectiveUses() []Use {
	if len(l.Uses) == 0 {
		return DefaultUses(l.Kind)
	}
	out := make([]Use, 0, len(l.Uses))
	for _, u := range l.Uses {
		out = append(out, Use(u))
	}
	return out
}

// Allows reports whether the entry may be picked for use.
func (l LLM) Allows(use Use) bool { return slices.Contains(l.EffectiveUses(), use) }

// normalizeUses trims, lower-cases and de-duplicates an entry's list and
// refuses an unknown value.
func normalizeUses(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	var out []string
	for _, v := range in {
		v = strings.ToLower(strings.TrimSpace(v))
		switch Use(v) {
		case UsePlan, UseTask, UseCheck, UseHelper:
		default:
			return nil, fmt.Errorf("unknown use %q (allowed: %s, %s, %s, %s; an empty list means the kind's default)",
				v, UsePlan, UseTask, UseCheck, UseHelper)
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out, nil
}

// useRefusedMarker starts every refusal's text, so a refusal is still
// recognised after it has crossed the daemon's own loopback as text.
const useRefusedMarker = "model use refused: "

// UseRefusedError is a refusal to pick a model entry for automated work.
type UseRefusedError struct{ reason string }

func (e *UseRefusedError) Error() string { return useRefusedMarker + e.reason }

// NoRetry marks a refusal as final: trying the same start again cannot pass.
func (e *UseRefusedError) NoRetry() bool { return true }

// IsUseRefused reports whether err is a CheckUse refusal.
func IsUseRefused(err error) bool {
	if err == nil {
		return false
	}
	var r *UseRefusedError
	return errors.As(err, &r) || strings.Contains(err.Error(), useRefusedMarker)
}

// useWords names each use in a refusal.
var useWords = map[Use]string{UsePlan: "planning", UseTask: "task work", UseCheck: "checking work", UseHelper: "helper jobs"}

// CheckUse refuses use for the model entry ref names. ref is a registry entry
// name or a bare kind ("ollama", "claude-code"). With no entry of that name,
// or no registry, the kind's default applies. A ref that is neither is refused.
func CheckUse(reg *Registry, ref string, use Use) error {
	var entry *LLM
	if reg != nil {
		if l, err := reg.Get(ref); err == nil {
			entry = l
		}
	}
	registered := entry != nil
	if !registered {
		if !validKind(Kind(ref)) {
			return &UseRefusedError{fmt.Sprintf("%q names no model entry or model kind, so it is not allowed for %s", ref, useWords[use])}
		}
		entry = &LLM{Name: ref, Kind: Kind(ref)}
	}
	if entry.Allows(use) {
		return nil
	}
	allowed := make([]string, 0, 4)
	for _, u := range entry.EffectiveUses() {
		allowed = append(allowed, string(u))
	}
	if len(allowed) == 0 {
		allowed = []string{"nothing"}
	}
	fix := fmt.Sprintf("pick an entry that allows %q, or change this one with: datawatch llm update %s --uses <list>", use, entry.Name)
	if !registered {
		fix = fmt.Sprintf("pick an entry that allows %q, or add an entry named %q with that use", use, entry.Name)
	}
	return &UseRefusedError{fmt.Sprintf("model entry %q (kind %s) is not allowed for %s; its allowed uses are: %s. To go on, %s",
		entry.Name, entry.Kind, useWords[use], strings.Join(allowed, ", "), fix)}
}

// CheckStartUse is CheckUse for a session start. launches is the backend the
// start really runs; chosen is the entry or kind the caller named, "" for none.
// A start that runs the shell backend runs a command and no model, so it needs
// no use. A named entry of the launched kind is checked by itself; any other
// named choice must pass as well as what is launched.
func CheckStartUse(reg *Registry, chosen, launches string, use Use) error {
	kindOf := func(ref string) (Kind, bool) {
		if reg != nil {
			if l, err := reg.Get(ref); err == nil && l != nil {
				return l.Kind, true
			}
		}
		return Kind(ref), false
	}
	launchKind, _ := kindOf(launches)
	if launchKind == KindShell {
		return nil
	}
	if chosen == "" || chosen == launches {
		return CheckUse(reg, launches, use)
	}
	if err := CheckUse(reg, chosen, use); err != nil {
		return err
	}
	if k, registered := kindOf(chosen); registered && k == launchKind {
		return nil
	}
	return CheckUse(reg, launches, use)
}
