// Package settings is the one table of settings: each is declared once and is
// read and written through the levels it names.
package settings

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"sync"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/federation"
)

type Level string

// The levels. The one for everything keeps the word the project policy already
// reports for it ("daemon"), as do project and Automaton.
const (
	LevelAll        = Level(config.PolicySourceDaemon)
	LevelProduct    = Level("product")
	LevelProject    = Level(config.PolicySourceProject)
	LevelPack       = Level("pack")
	LevelAutomation = Level("automation")
	LevelAutomaton  = Level(config.PolicySourceAutomaton)
	LevelTask       = Level("task")
)

// Levels is the order of resolution, widest first.
var Levels = []Level{LevelAll, LevelProduct, LevelProject, LevelPack, LevelAutomation, LevelAutomaton, LevelTask}

// Scope names what the caller is acting in; an empty id skips that level.
type Scope struct {
	Product, Project, Pack, Automation, Automaton, Task string
}

func (s Scope) id(l Level) string {
	return map[Level]string{
		LevelProduct: s.Product, LevelProject: s.Project, LevelPack: s.Pack,
		LevelAutomation: s.Automation, LevelAutomaton: s.Automaton, LevelTask: s.Task,
	}[l]
}

// LevelStore holds the values set below LevelAll; LevelAll lives in Config.
type LevelStore interface {
	Get(level Level, id, key string) (value any, ok bool, err error)
	Set(level Level, id, key string, value any) error
}

type Kind string

const (
	Bool   Kind = "bool"
	Int    Kind = "int"
	Float  Kind = "float"
	String Kind = "string"
	Enum   Kind = "enum"
	List   Kind = "list"
)

type Type struct {
	Kind     Kind
	Min, Max *float64
	// Values are an enum's words; their order is what Tighter ranks.
	Values []string
}

type Tighter string

// Higher and lower rank numbers, bools (true is higher) and enums (a later
// value is higher); adding suits a deny list and removing an allow list.
const (
	TighterHigher   Tighter = "higher"
	TighterLower    Tighter = "lower"
	TighterAdding   Tighter = "adding"
	TighterRemoving Tighter = "removing"
)

// Who says who may change a setting. It is recorded here; the caller of Apply
// knows who is asking and applies it.
type Who struct {
	Capability         string
	OperatorOnly       bool
	BootstrapProtected bool
}

type Setting struct {
	Key         string
	Type        Type
	Default     any
	Levels      []Level
	Who         Who
	Description string
	// Field returns a pointer to the value in cfg: *bool, *int, *float64,
	// *string or *[]string.
	Field   func(cfg *config.Config) any
	Control bool
	Tighter Tighter
	Restart bool
	Secret  bool
}

const secretUnchanged = "***"

var (
	mu    sync.RWMutex
	table = map[string]Setting{}
)

func Declare(s Setting) error {
	if err := s.check(); err != nil {
		return fmt.Errorf("declare setting %q: %w", s.Key, err)
	}
	if s.Who == (Who{}) {
		s.Who.Capability = federation.CapConfigWrite
	}
	mu.Lock()
	defer mu.Unlock()
	if _, ok := table[s.Key]; ok {
		return fmt.Errorf("declare setting %q: already declared", s.Key)
	}
	table[s.Key] = s
	return nil
}

func (s Setting) check() error {
	if s.Key == "" {
		return errors.New("no key")
	}
	if !slices.Contains(s.Levels, LevelAll) {
		return fmt.Errorf("levels must include %s", LevelAll)
	}
	for _, l := range s.Levels {
		if !slices.Contains(Levels, l) {
			return fmt.Errorf("unknown level %q", l)
		}
	}
	if s.Field == nil {
		return errors.New("no accessor into the config")
	}
	var fits bool
	switch s.Field(&config.Config{}).(type) {
	case *bool:
		fits = s.Type.Kind == Bool
	case *int:
		fits = s.Type.Kind == Int
	case *float64:
		fits = s.Type.Kind == Float
	case *string:
		fits = s.Type.Kind == String || s.Type.Kind == Enum
	case *[]string:
		fits = s.Type.Kind == List
	}
	if !fits {
		return fmt.Errorf("the accessor does not fit a %q value", s.Type.Kind)
	}
	if s.Type.Kind == Enum && len(s.Type.Values) == 0 {
		return errors.New("an enum needs its values")
	}
	if s.Default != nil {
		if _, err := s.Type.value(s.Default); err != nil {
			return fmt.Errorf("default: %w", err)
		}
	} else if zero, ok := map[Kind]any{Int: 0, Float: 0.0, Enum: ""}[s.Type.Kind]; ok {
		if _, err := s.Type.value(zero); err != nil {
			return errors.New("needs a default: its type does not allow an unset value")
		}
	}
	if s.Secret && s.Type.Kind != String {
		return errors.New("only a string can be secret")
	}
	if !s.Control {
		return nil
	}
	ranked := s.Tighter == TighterHigher || s.Tighter == TighterLower
	listed := s.Tighter == TighterAdding || s.Tighter == TighterRemoving
	switch {
	case s.Type.Kind == String:
		return errors.New("a string has no order, so it cannot be a control")
	case s.Type.Kind == List && !listed, s.Type.Kind != List && !ranked:
		return fmt.Errorf("tighter %q does not fit a %q control", s.Tighter, s.Type.Kind)
	}
	return nil
}

func Lookup(key string) (Setting, bool) {
	mu.RLock()
	defer mu.RUnlock()
	s, ok := table[key]
	return s, ok
}

func All() []Setting {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]Setting, 0, len(table))
	for _, s := range table {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func (t Type) value(v any) (any, error) {
	switch t.Kind {
	case Bool:
		switch x := v.(type) {
		case bool:
			return x, nil
		case float64:
			return x != 0, nil
		case string:
			// The words the config write already takes for a bool.
			switch x {
			case "true", "yes", "1":
				return true, nil
			case "false", "no", "0":
				return false, nil
			}
		}
		return nil, fmt.Errorf("%v is not true or false", v)
	case Int, Float:
		var n float64
		switch x := v.(type) {
		case int:
			n = float64(x)
		case float64:
			n = x
		default:
			return nil, fmt.Errorf("%v is not a number", v)
		}
		if t.Min != nil && n < *t.Min {
			return nil, fmt.Errorf("%v is below the minimum %v", v, *t.Min)
		}
		if t.Max != nil && n > *t.Max {
			return nil, fmt.Errorf("%v is above the maximum %v", v, *t.Max)
		}
		if t.Kind == Float {
			return n, nil
		}
		if n != math.Trunc(n) || math.Abs(n) > 1<<53 {
			return nil, fmt.Errorf("%v is not a whole number", v)
		}
		return int(n), nil
	case String, Enum:
		x, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%v is not text", v)
		}
		if t.Kind == Enum && !slices.Contains(t.Values, x) {
			return nil, fmt.Errorf("%q is not one of %v", x, t.Values)
		}
		return x, nil
	case List:
		switch x := v.(type) {
		case []string:
			return slices.Clone(x), nil
		case []any:
			out := make([]string, 0, len(x))
			for _, item := range x {
				s, ok := item.(string)
				if !ok {
					return nil, fmt.Errorf("list item %v is not text", item)
				}
				out = append(out, s)
			}
			return out, nil
		}
		return nil, fmt.Errorf("%v is not a list", v)
	}
	return nil, fmt.Errorf("unknown kind %q", t.Kind)
}

// base is the LevelAll value. An empty text or list, or a zero the type does
// not allow, means unset; a real 0 or false is the value.
func (s Setting) base(cfg *config.Config) any {
	var v any
	unset := false
	switch p := s.Field(cfg).(type) {
	case *bool:
		v = *p
	case *int:
		v = *p
		_, err := s.Type.value(*p)
		unset = *p == 0 && err != nil
	case *float64:
		v = *p
		_, err := s.Type.value(*p)
		unset = *p == 0 && err != nil
	case *string:
		v, unset = *p, *p == ""
	case *[]string:
		v, unset = slices.Clone(*p), len(*p) == 0
	}
	if unset && s.Default != nil {
		if d, err := s.Type.value(s.Default); err == nil {
			return d
		}
	}
	return v
}

func (s Setting) set(cfg *config.Config, v any) {
	switch p := s.Field(cfg).(type) {
	case *bool:
		*p = v.(bool)
	case *int:
		*p = v.(int)
	case *float64:
		*p = v.(float64)
	case *string:
		*p = v.(string)
	case *[]string:
		*p = v.([]string)
	}
}

func (s Setting) rank(v any) float64 {
	switch x := v.(type) {
	case bool:
		if x {
			return 1
		}
		return 0
	case int:
		return float64(x)
	case float64:
		return x
	case string:
		return float64(slices.Index(s.Type.Values, x))
	}
	return 0
}

// tighten combines a control's value with a lower level's one. loosened means
// the lower value asked for something looser, which the result leaves out.
func (s Setting) tighten(cur, next any) (out any, changed, loosened bool) {
	if s.Type.Kind == List {
		have, want := cur.([]string), next.([]string)
		lacks := func(list []string) func(string) bool {
			return func(item string) bool { return !slices.Contains(list, item) }
		}
		if s.Tighter == TighterAdding {
			merged := slices.Clone(have)
			for _, item := range want {
				if !slices.Contains(merged, item) {
					merged = append(merged, item)
				}
			}
			return merged, len(merged) != len(have), slices.ContainsFunc(have, lacks(want))
		}
		kept := slices.DeleteFunc(slices.Clone(have), lacks(want))
		return kept, len(kept) != len(have), slices.ContainsFunc(want, lacks(have))
	}
	diff := s.rank(next) - s.rank(cur)
	if s.Tighter == TighterLower {
		diff = -diff
	}
	if diff > 0 {
		return next, true, false
	}
	return cur, false, diff < 0
}

type Resolved struct {
	Value any
	// Level is the level the value came from; a default counts as LevelAll.
	Level Level
	// Clamped means a looser value of a control was found below and ignored.
	Clamped bool
}

// Resolve reads key for scope. A lower level replaces a plain setting and can
// only tighten a control. store may be nil when only LevelAll is wanted.
func Resolve(cfg *config.Config, store LevelStore, scope Scope, key string) (Resolved, error) {
	s, ok := Lookup(key)
	if !ok {
		return Resolved{}, fmt.Errorf("no such setting %q", key)
	}
	return s.resolve(cfg, store, scope, "")
}

func (s Setting) resolve(cfg *config.Config, store LevelStore, scope Scope, before Level) (Resolved, error) {
	r := Resolved{Value: s.base(cfg), Level: LevelAll}
	if s.Control {
		if _, err := s.Type.value(r.Value); err != nil {
			return Resolved{}, fmt.Errorf("%s at level %s: %w", s.Key, LevelAll, err)
		}
	}
	for _, level := range Levels[1:] {
		if level == before {
			break
		}
		id := scope.id(level)
		if store == nil || id == "" || !slices.Contains(s.Levels, level) {
			continue
		}
		raw, ok, err := store.Get(level, id, s.Key)
		if err != nil {
			return Resolved{}, fmt.Errorf("read %s at level %s: %w", s.Key, level, err)
		}
		if !ok {
			continue
		}
		v, err := s.Type.value(raw)
		if err != nil {
			if s.Secret {
				return Resolved{}, fmt.Errorf("%s at level %s: not text", s.Key, level)
			}
			return Resolved{}, fmt.Errorf("%s at level %s: %w", s.Key, level, err)
		}
		if !s.Control {
			r.Value, r.Level = v, level
			continue
		}
		out, changed, loosened := s.tighten(r.Value, v)
		r.Clamped = r.Clamped || loosened
		if changed {
			r.Value, r.Level = out, level
		}
	}
	return r, nil
}

// Answer is what Apply did with one key; Reason is set only on a refusal.
type Answer struct {
	Key    string
	Stored bool
	Reason string
}

// Apply writes patch at level and answers every key, ordered by key. A refused
// key does not stop the others.
func Apply(cfg *config.Config, store LevelStore, level Level, scope Scope, patch map[string]any) []Answer {
	keys := make([]string, 0, len(patch))
	for k := range patch {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Answer, 0, len(keys))
	for _, key := range keys {
		a := Answer{Key: key, Stored: true}
		if err := apply(cfg, store, level, scope, key, patch[key]); err != nil {
			a.Stored, a.Reason = false, err.Error()
		}
		out = append(out, a)
	}
	return out
}

func apply(cfg *config.Config, store LevelStore, level Level, scope Scope, key string, raw any) error {
	s, ok := Lookup(key)
	if !ok {
		return fmt.Errorf("no such setting %q", key)
	}
	if !slices.Contains(s.Levels, level) {
		return fmt.Errorf("%s cannot be set at level %s", key, level)
	}
	v, err := s.Type.value(raw)
	if err != nil {
		if s.Secret {
			return fmt.Errorf("%s: not text", key)
		}
		return fmt.Errorf("%s: %w", key, err)
	}
	// A client that sends back the masked read must not overwrite the secret.
	if s.Secret && v == secretUnchanged {
		return nil
	}
	if level == LevelAll {
		s.set(cfg, v)
		return nil
	}
	id := scope.id(level)
	if store == nil || id == "" {
		return fmt.Errorf("%s: nothing to store it in at level %s", key, level)
	}
	if s.Control {
		floor, err := s.resolve(cfg, store, scope, level)
		if err != nil {
			return err
		}
		if _, _, loosened := s.tighten(floor.Value, v); loosened {
			return fmt.Errorf("%s at level %s may not be looser than %v", key, level, floor.Value)
		}
	}
	return store.Set(level, id, key, v)
}
