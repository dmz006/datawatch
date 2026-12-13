package settings

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

type memoryStore map[string]any

func (m memoryStore) Get(level Level, id, key string) (any, bool, error) {
	v, ok := m[fmt.Sprint(level, "/", id, "/", key)]
	return v, ok, nil
}

func (m memoryStore) Set(level Level, id, key string, value any) error {
	m[fmt.Sprint(level, "/", id, "/", key)] = value
	return nil
}

var testScope = Scope{Project: "p1", Automaton: "a1", Task: "t1"}

func declareForTest(t *testing.T, list ...Setting) {
	t.Helper()
	mu.Lock()
	before := maps.Clone(table)
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		table = before
		mu.Unlock()
	})
	for _, s := range list {
		if err := Declare(s); err != nil {
			t.Fatalf("Declare %s: %v", s.Key, err)
		}
	}
}

var controlLevels = []Level{LevelAll, LevelProject, LevelAutomaton, LevelTask}

func testControls() []Setting {
	return []Setting{
		{Key: "test.number", Type: Type{Kind: Int}, Levels: controlLevels, Control: true, Tighter: TighterLower,
			Field: func(c *config.Config) any { return &c.Proxy.HealthInterval }},
		{Key: "test.bool", Type: Type{Kind: Bool}, Levels: controlLevels, Control: true, Tighter: TighterHigher,
			Field: func(c *config.Config) any { return &c.Proxy.Enabled }},
		{Key: "test.enum", Type: Type{Kind: Enum, Values: []string{"off", "warn", "block"}}, Default: "off",
			Levels: controlLevels, Control: true, Tighter: TighterHigher,
			Field: func(c *config.Config) any { return &c.Hostname }},
		{Key: "test.deny", Type: Type{Kind: List}, Levels: controlLevels, Control: true, Tighter: TighterAdding,
			Field: func(c *config.Config) any { return &c.NotifyExclude }},
		{Key: "test.allow", Type: Type{Kind: List}, Levels: controlLevels, Control: true, Tighter: TighterRemoving,
			Field: func(c *config.Config) any { return &c.Session.GitignoreArtifacts }},
		{Key: "test.float", Type: Type{Kind: Float}, Levels: controlLevels, Control: true, Tighter: TighterLower,
			Field: func(c *config.Config) any { return &c.OpenCode.BuildTemperature }},
	}
}

// Source: settings table design, section C: a lower level may tighten a control and never loosen it.
func TestLowerLevelCannotLoosen(t *testing.T) {
	declareForTest(t, testControls()...)
	cases := []struct {
		key                   string
		floor, loose, tighter any
	}{
		{"test.number", 10, 20, 5},
		{"test.float", 10.5, 20.5, 5.5},
		{"test.bool", true, false, true},
		{"test.enum", "warn", "off", "block"},
		{"test.deny", []string{"a"}, []string{"b"}, []string{"a", "b"}},
		{"test.allow", []string{"a", "b"}, []string{"a", "c"}, []string{"a"}},
	}
	scope := testScope
	for _, c := range cases {
		for _, level := range controlLevels[1:] {
			t.Run(c.key+"/"+string(level), func(t *testing.T) {
				cfg, store := &config.Config{}, memoryStore{}
				if r := Apply(cfg, store, LevelAll, scope, map[string]any{c.key: c.floor}); !r[0].Stored {
					t.Fatalf("write at all: %+v", r)
				}
				r := Apply(cfg, store, level, scope, map[string]any{c.key: c.loose})
				if len(r) != 1 || r[0].Stored || len(store) != 0 {
					t.Fatalf("a loosening write at %s = %+v, store %v; want refused", level, r, store)
				}
				for _, word := range []string{c.key, string(level), fmt.Sprint(c.floor)} {
					if !strings.Contains(r[0].Reason, word) {
						t.Fatalf("reason %q does not name %q", r[0].Reason, word)
					}
				}

				id := map[Level]string{LevelProject: "p1", LevelAutomaton: "a1", LevelTask: "t1"}[level]
				if err := store.Set(level, id, c.key, c.loose); err != nil {
					t.Fatal(err)
				}
				got, err := Resolve(cfg, store, scope, c.key)
				if err != nil {
					t.Fatal(err)
				}
				want := c.floor
				if c.key == "test.deny" {
					want = []string{"a", "b"}
				}
				if c.key == "test.allow" {
					want = []string{"a"}
				}
				if !got.Clamped || !reflect.DeepEqual(got.Value, want) {
					t.Fatalf("hand-edited loosening value read as %+v, want %v clamped", got, want)
				}

				clear(store)
				if r := Apply(cfg, store, level, scope, map[string]any{c.key: c.tighter}); !r[0].Stored {
					t.Fatalf("a tightening write at %s was refused: %+v", level, r)
				}
				got, err = Resolve(cfg, store, scope, c.key)
				if err != nil || got.Clamped || !reflect.DeepEqual(got.Value, c.tighter) {
					t.Fatalf("after tightening = %+v err=%v, want %v", got, err, c.tighter)
				}
				if !reflect.DeepEqual(c.tighter, c.floor) && got.Level != level {
					t.Fatalf("value came from %s, want %s", got.Level, level)
				}
			})
		}
	}

	t.Run("a level between is a floor too", func(t *testing.T) {
		cfg, store := &config.Config{}, memoryStore{}
		Apply(cfg, store, LevelAll, scope, map[string]any{"test.number": 10})
		Apply(cfg, store, LevelProject, scope, map[string]any{"test.number": 3})
		for _, level := range []Level{LevelAutomaton, LevelTask} {
			if r := Apply(cfg, store, level, scope, map[string]any{"test.number": 7}); r[0].Stored {
				t.Fatalf("%s loosened the project's limit: %+v", level, r)
			}
		}
		if r := Apply(cfg, store, LevelAll, scope, map[string]any{"test.number": 100}); !r[0].Stored {
			t.Fatalf("a write at all is not limited: %+v", r)
		}
		got, err := Resolve(cfg, store, scope, "test.number")
		if err != nil || got.Value != 3 || got.Level != LevelProject || got.Clamped {
			t.Fatalf("resolved = %+v err=%v, want 3 from project", got, err)
		}
	})

	t.Run("a mistyped top value is no floor to loosen", func(t *testing.T) {
		cfg, store := &config.Config{Hostname: "Block"}, memoryStore{}
		r := Apply(cfg, store, LevelProject, scope, map[string]any{"test.enum": "off"})
		if r[0].Stored || len(store) != 0 || !strings.Contains(r[0].Reason, "test.enum") {
			t.Fatalf("a write under a mistyped top value = %+v, store %v; want refused by key", r, store)
		}
		if got, err := Resolve(cfg, store, scope, "test.enum"); err == nil || !strings.Contains(err.Error(), "test.enum") {
			t.Fatalf("a mistyped top value read as %+v err=%v, want an error that names the key", got, err)
		}
	})
}

// Source: design read 2, section 3 changes 7 to 9: each key is stored or refused by name; others are stored.
func TestApplyAnswersEveryKey(t *testing.T) {
	one := 1.0
	declareForTest(t,
		Setting{Key: "test.size", Type: Type{Kind: Int, Min: &one}, Default: 30, Levels: []Level{LevelAll},
			Field: func(c *config.Config) any { return &c.Proxy.RequestTimeout }},
		Setting{Key: "test.plain", Type: Type{Kind: Int}, Levels: []Level{LevelAll, LevelProject},
			Field: func(c *config.Config) any { return &c.Proxy.HealthInterval }},
		Setting{Key: "test.token", Type: Type{Kind: String}, Secret: true, Levels: []Level{LevelAll},
			Field: func(c *config.Config) any { return &c.Hostname }},
	)
	cfg, store := &config.Config{}, memoryStore{}

	got, err := Resolve(cfg, store, testScope, "test.size")
	if err != nil || got.Value != 30 || got.Level != LevelAll || string(got.Level) != "daemon" {
		t.Fatalf("unset = %+v err=%v, want the default at the level stored as daemon", got, err)
	}
	cfg.Hostname = "kept"
	answers := Apply(cfg, store, LevelAll, testScope,
		map[string]any{"test.size": float64(0), "test.plain": float64(7), "test.token": "***", "test.nosuch": 1})
	stored := map[string]bool{}
	for _, a := range answers {
		stored[a.Key] = a.Stored
		if a.Stored == (a.Reason != "") {
			t.Fatalf("answer %+v: a reason belongs to a refusal only", a)
		}
	}
	want := map[string]bool{"test.size": false, "test.plain": true, "test.token": true, "test.nosuch": false}
	if !reflect.DeepEqual(stored, want) || cfg.Proxy.HealthInterval != 7 || cfg.Proxy.RequestTimeout != 0 || cfg.Hostname != "kept" {
		t.Fatalf("answers %+v cfg %+v token %q", answers, cfg.Proxy, cfg.Hostname)
	}
	for key, bad := range map[string]any{"test.size": "5", "test.plain": 1.5, "test.token": 4} {
		if r := Apply(cfg, store, LevelAll, testScope, map[string]any{key: bad}); r[0].Stored {
			t.Fatalf("%s accepted %v of the wrong type", key, bad)
		}
	}
	if r := Apply(cfg, store, LevelProject, testScope, map[string]any{"test.size": 5}); r[0].Stored {
		t.Fatalf("a level the setting does not declare was accepted: %+v", r)
	}
	if r := Apply(cfg, store, LevelProject, Scope{}, map[string]any{"test.plain": 9}); r[0].Stored {
		t.Fatalf("a project write with no project was accepted: %+v", r)
	}
	if r := Apply(cfg, store, LevelProject, testScope, map[string]any{"test.plain": 99}); !r[0].Stored {
		t.Fatalf("a setting that is no control may be loosened below: %+v", r)
	}
	got, err = Resolve(cfg, store, testScope, "test.plain")
	if err != nil || got.Value != 99 || got.Level != LevelProject || got.Clamped {
		t.Fatalf("plain override = %+v err=%v, want 99 from project", got, err)
	}
	if s, ok := Lookup("test.size"); !ok || s.Who.Capability != "config:write" {
		t.Fatalf("Lookup = %+v ok=%v, want config:write as who may change it", s.Who, ok)
	}
	var keys []string
	for _, s := range All() {
		keys = append(keys, s.Key)
	}
	if !reflect.DeepEqual(keys, []string{"test.plain", "test.size", "test.token"}) {
		t.Fatalf("All = %v", keys)
	}
}

// Source: settings table design, section B: a string cannot be tightened, and a key is declared once.
func TestDeclareRefusesWhatTheTableCannotHold(t *testing.T) {
	field := func(c *config.Config) any { return &c.Hostname }
	ok := Setting{Key: "test.ok", Type: Type{Kind: String}, Levels: []Level{LevelAll}, Field: field}
	declareForTest(t, ok)
	for name, change := range map[string]func(*Setting){
		"twice":                  func(s *Setting) { s.Key = "test.ok" },
		"no key":                 func(s *Setting) { s.Key = "" },
		"no levels":              func(s *Setting) { s.Levels = nil },
		"unknown level":          func(s *Setting) { s.Levels = []Level{LevelAll, "nowhere"} },
		"string control":         func(s *Setting) { s.Control, s.Tighter = true, TighterLower },
		"no accessor":            func(s *Setting) { s.Field = nil },
		"wrong accessor":         func(s *Setting) { s.Type.Kind = Int },
		"bad default":            func(s *Setting) { s.Default = 4 },
		"enum without values":    func(s *Setting) { s.Type.Kind = Enum },
		"enum without a default": func(s *Setting) { s.Type = Type{Kind: Enum, Values: []string{"off", "on"}} },
		"secret that is no text": func(s *Setting) {
			s.Type.Kind, s.Secret, s.Field = Bool, true, func(c *config.Config) any { return &c.Proxy.Enabled }
		},
		"tighter that does not fit": func(s *Setting) {
			s.Type.Kind, s.Control, s.Tighter, s.Field = Bool, true, TighterAdding, func(c *config.Config) any { return &c.Proxy.Enabled }
		},
	} {
		s := ok
		s.Key = "test.other"
		change(&s)
		if err := Declare(s); err == nil {
			t.Errorf("%s: Declare accepted %+v", name, s)
		}
	}
}

// Source: design read 2, section 3 change 7: a secret is answered masked, never with its value.
func TestRefusalNeverCarriesASecret(t *testing.T) {
	declareForTest(t, Setting{Key: "test.secret", Type: Type{Kind: String}, Secret: true,
		Levels: []Level{LevelAll, LevelProject}, Field: func(c *config.Config) any { return &c.Hostname }})
	r := Apply(&config.Config{}, memoryStore{}, LevelAll, testScope, map[string]any{"test.secret": 987654})
	if r[0].Stored || strings.Contains(r[0].Reason, "987654") {
		t.Fatalf("write answer = %+v, want a refusal without the value", r)
	}
	_, err := Resolve(&config.Config{}, memoryStore{"project/p1/test.secret": 987654}, testScope, "test.secret")
	if err == nil || strings.Contains(err.Error(), "987654") {
		t.Fatalf("read error = %v, want an error without the value", err)
	}
}

type brokenStore struct{ memoryStore }

func (brokenStore) Get(Level, string, string) (any, bool, error) {
	return nil, false, errors.New("unreadable")
}

// Source: settings table design, section C: a lower level may never loosen, so an unread level is no floor.
func TestUnreadableLevelRefusesReadAndWrite(t *testing.T) {
	declareForTest(t, testControls()...)
	store := brokenStore{memoryStore{}}
	if _, err := Resolve(&config.Config{}, store, testScope, "test.number"); err == nil {
		t.Fatal("a level that cannot be read was skipped")
	}
	r := Apply(&config.Config{}, store, LevelTask, testScope, map[string]any{"test.number": 1})
	if r[0].Stored || len(store.memoryStore) != 0 {
		t.Fatalf("write over an unreadable level = %+v", r)
	}
}

// Source: design read 2, section 3 change 8: a bad value is refused by key, a good one stored.
func TestApplyConvertsAndBoundsValues(t *testing.T) {
	ten := 10.0
	declareForTest(t,
		Setting{Key: "test.flag", Type: Type{Kind: Bool}, Levels: []Level{LevelAll},
			Field: func(c *config.Config) any { return &c.Proxy.Enabled }},
		Setting{Key: "test.capped", Type: Type{Kind: Int, Max: &ten}, Levels: []Level{LevelAll},
			Field: func(c *config.Config) any { return &c.Proxy.HealthInterval }},
		Setting{Key: "test.names", Type: Type{Kind: List}, Levels: []Level{LevelAll},
			Field: func(c *config.Config) any { return &c.NotifyExclude }},
	)
	cfg := &config.Config{}
	put := func(key string, v any) bool {
		return Apply(cfg, nil, LevelAll, Scope{}, map[string]any{key: v})[0].Stored
	}
	for word, want := range map[any]bool{"true": true, "yes": true, "1": true, "false": false, "no": false, "0": false, float64(1): true} {
		cfg.Proxy.Enabled = !want
		if !put("test.flag", word) || cfg.Proxy.Enabled != want {
			t.Fatalf("%v stored as %v, want %v", word, cfg.Proxy.Enabled, want)
		}
	}
	if put("test.flag", "maybe") || put("test.capped", 11) || put("test.names", []any{"a", 2}) || put("test.names", "a") {
		t.Fatalf("a bad value was stored: %+v %v", cfg.Proxy, cfg.NotifyExclude)
	}
	if !put("test.names", []any{"a", "b"}) || strings.Join(cfg.NotifyExclude, ",") != "a,b" {
		t.Fatalf("list = %v", cfg.NotifyExclude)
	}
}

// Source: settings table design, section C: a lower level may never loosen, so a bad value refuses the read.
func TestBadLowerValueRefusesTheRead(t *testing.T) {
	declareForTest(t, testControls()...)
	if _, err := Resolve(&config.Config{}, memoryStore{"project/p1/test.number": "lots"}, testScope, "test.number"); err == nil {
		t.Fatal("a bad value at a lower level was read without an error")
	}
}

// Source: settings table design, section B: a key is one the table declares, so any other is refused.
func TestUnknownKeyRefusesTheRead(t *testing.T) {
	if _, err := Resolve(&config.Config{}, nil, testScope, "test.none"); err == nil {
		t.Fatal("a key outside the table was read without an error")
	}
}
