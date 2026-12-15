package config

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDependencyUpdateDefaults(t *testing.T) {
	var c DependencyUpdateConfig
	if c.EffectiveEnabled() || c.EffectiveSchedule() != "monday 05:00" || c.EffectiveMaxMajors() != 5 {
		t.Fatalf("bad defaults: %v %q %d", c.EffectiveEnabled(), c.EffectiveSchedule(), c.EffectiveMaxMajors())
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	f, z := false, 0
	c = DependencyUpdateConfig{Enabled: &f, MaxMajors: &z, Schedule: "  friday 23:59 "}
	if c.EffectiveEnabled() || c.EffectiveMaxMajors() != 0 || c.EffectiveSchedule() != "friday 23:59" {
		t.Fatal("explicit values must win")
	}
}

func TestDependencyUpdateSchedule(t *testing.T) {
	for _, ok := range []string{"monday 05:00", "SUNDAY 23:59", "Friday 00:00"} {
		if err := (DependencyUpdateConfig{Schedule: ok}).Validate(); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"mon 05:00", "monday", "monday 5:00", "monday 24:00", "monday 05:60", "monday 05:00 x", "someday 05:00", "monday ab:cd"} {
		err := (DependencyUpdateConfig{Schedule: bad}).Validate()
		if err == nil || !strings.Contains(err.Error(), "weekday HH:MM") {
			t.Errorf("%q: want error naming the form, got %v", bad, err)
		}
	}
}

func TestDependencyUpdateMaxMajorsBounds(t *testing.T) {
	for _, n := range []int{0, 5, 20} {
		n := n
		if err := (DependencyUpdateConfig{MaxMajors: &n}).Validate(); err != nil {
			t.Errorf("%d: %v", n, err)
		}
	}
	for _, n := range []int{-1, 21} {
		n := n
		err := (DependencyUpdateConfig{MaxMajors: &n}).Validate()
		if err == nil || !strings.Contains(err.Error(), "0 to 20") {
			t.Errorf("%d: got %v", n, err)
		}
	}
}

func TestDependencyUpdateYAMLRoundTrip(t *testing.T) {
	f, n := false, 0
	in := DependencyUpdateConfig{Enabled: &f, Schedule: "tuesday 06:30", MaxMajors: &n}
	b, err := yaml.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out DependencyUpdateConfig
	if err := yaml.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.EffectiveEnabled() || out.Schedule != "tuesday 06:30" || out.MaxMajors == nil || *out.MaxMajors != 0 {
		t.Fatalf("round trip lost values: %s", b)
	}
	var empty DependencyUpdateConfig
	if err := yaml.Unmarshal([]byte("{}"), &empty); err != nil || empty.EffectiveEnabled() {
		t.Fatal("unset must read false")
	}
}

func TestAutonomousAutomationDependencyUpdateWired(t *testing.T) {
	var a AutonomousAutomationConfig
	if err := yaml.Unmarshal([]byte("dependency_update:\n  max_majors: 3\n"), &a); err != nil {
		t.Fatal(err)
	}
	if a.DependencyUpdate.EffectiveMaxMajors() != 3 {
		t.Fatal("block not wired")
	}
}

// Source: docs/howto/automation-dependency-update.md, "Dependency update": The weekly dependency update is off by default
func TestDependencyUpdateTemplateShowsSwitchInEffect(t *testing.T) {
	on := true
	for _, tc := range []struct {
		name string
		set  *bool
		want bool
	}{{"unset", nil, false}, {"switched on", &on, true}} {
		cfg := &Config{}
		cfg.Autonomous.Automation.DependencyUpdate.Enabled = tc.set
		var got struct {
			Autonomous struct {
				Automation struct {
					DependencyUpdate struct {
						Enabled *bool `yaml:"enabled"`
					} `yaml:"dependency_update"`
				} `yaml:"automation"`
			} `yaml:"autonomous"`
		}
		text := GenerateAnnotatedConfig(cfg)
		start := strings.Index(text, "\nautonomous:\n  automation:\n    # Weekly dependency update")
		if start < 0 {
			t.Fatalf("%s: no dependency update block in the template", tc.name)
		}
		block := text[start:]
		if end := strings.Index(block, "\n\n"); end >= 0 {
			block = block[:end]
		}
		if err := yaml.Unmarshal([]byte(block), &got); err != nil {
			t.Fatalf("%s: template block does not parse: %v\n%s", tc.name, err, block)
		}
		e := got.Autonomous.Automation.DependencyUpdate.Enabled
		if e == nil || *e != tc.want {
			t.Errorf("%s: want template enabled %v, got block\n%s", tc.name, tc.want, block)
		}
		for _, says := range []string{"Default false (off)", "scripts/dependency-outdated.sh", "scripts/dependency-update-summary.py"} {
			if !strings.Contains(block, says) {
				t.Errorf("%s: the template does not say %q\n%s", tc.name, says, block)
			}
		}
	}
}
