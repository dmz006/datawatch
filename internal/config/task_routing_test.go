package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fakeChecks() TaskRoutingChecks {
	return TaskRoutingChecks{
		BackendKnown: func(b string) bool { return b == "pi-prompt" || b == "claude-code" },
		ModelPairs: func(b, m string) error {
			if b == "claude-code" && strings.Contains(m, "/") {
				return errors.New("mismatch")
			}
			return nil
		},
	}
}

func TestTaskRoutingDefaultTable(t *testing.T) {
	d := DefaultTaskRouting()
	p := d.Profiles[TaskRoutingDefaultProfile]
	for ty, r := range p {
		if r != (TaskRoutingRow{}) {
			t.Errorf("%s: shipped row is not empty: %+v", ty, r)
		}
	}
	if len(p) != len(TaskRoutingTaskTypes()) {
		t.Errorf("default profile covers %d types, want %d", len(p), len(TaskRoutingTaskTypes()))
	}
	if errs := ValidateTaskRouting(d, fakeChecks()); len(errs) != 0 {
		t.Errorf("default table invalid: %v", errs)
	}
}

func TestTaskRoutingValidateProblems(t *testing.T) {
	cfg := DefaultTaskRouting()
	p := cfg.Profiles["default"]
	p[TaskTypeDocsSet] = TaskRoutingRow{WorkerBackend: "nope", WorkerModel: "x"}
	p["bogus_type"] = TaskRoutingRow{WorkerBackend: "pi-prompt"}
	p[TaskTypeTests] = TaskRoutingRow{WorkerBackend: "claude-code", WorkerModel: "ollama/qwen3.8:27b"}
	cfg.ActiveProfile = "missing"
	errs := ValidateTaskRouting(cfg, fakeChecks())
	if len(errs) < 4 {
		t.Fatalf("want every problem reported, got %v", errs)
	}
}

func TestTaskRoutingPremiumModelNeedsExplicitRow(t *testing.T) {
	for _, m := range []string{"claude-opus-5-5", "opus", "claude-fable-5-2"} {
		cfg := DefaultTaskRouting()
		cfg.Profiles["default"][TaskTypeUICode] = TaskRoutingRow{WorkerBackend: "claude-code", WorkerModel: m}
		if len(ValidateTaskRouting(cfg, fakeChecks())) == 0 {
			t.Errorf("%s accepted without explicit flag", m)
		}
		cfg.Profiles["default"][TaskTypeUICode] = TaskRoutingRow{WorkerBackend: "claude-code", WorkerModel: m, AllowPremiumModel: true}
		if errs := ValidateTaskRouting(cfg, fakeChecks()); len(errs) != 0 {
			t.Errorf("%s refused despite explicit flag: %v", m, errs)
		}
	}
	// A second choice naming opus on a row without the flag is refused.
	cfg := DefaultTaskRouting()
	r := cfg.Profiles["default"][TaskTypeUICode]
	r.SecondChoice = &TaskRoutingChoice{Backend: "claude-code", Model: "opus"}
	cfg.Profiles["default"][TaskTypeUICode] = r
	if len(ValidateTaskRouting(cfg, fakeChecks())) == 0 {
		t.Error("second choice opus accepted implicitly")
	}
}

func TestTaskRoutingWithDefaults(t *testing.T) {
	got := TaskRoutingWithDefaults(TaskRoutingConfig{Enabled: true})
	if !got.Enabled || got.ActiveProfile != "default" || len(got.Profiles) != 1 {
		t.Errorf("defaults not applied: %+v", got)
	}
}

// Source: docs/howto/automata-task-routing.md, "The shipped defaults": every row of the shipped `default` profile is empty; a profile you have saved is not changed
func TestShippedTaskRoutingRowsOnLoadAreEmptyAndSavedRowsAreKept(t *testing.T) {
	load := func(t *testing.T, block string) TaskRoutingConfig {
		t.Helper()
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte("autonomous:\n  task_routing:\n"+block), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Autonomous.TaskRouting
	}
	fresh := load(t, "    enabled: true\n")
	if !fresh.Enabled || fresh.ActiveProfile != TaskRoutingDefaultProfile {
		t.Fatalf("routing switched on with no profiles: %+v", fresh)
	}
	for _, taskType := range TaskRoutingTaskTypes() {
		row, ok := fresh.Profiles[TaskRoutingDefaultProfile][taskType]
		if !ok || row != (TaskRoutingRow{}) {
			t.Errorf("%s: shipped row present=%v, %+v; want a present, empty row", taskType, ok, row)
		}
	}
	saved := load(t, "    enabled: true\n    active_profile: default\n    profiles:\n      default:\n        docs_set: {worker_backend: my-llm, worker_model: my-model}\n")
	want := TaskRoutingProfile{TaskTypeDocsSet: {WorkerBackend: "my-llm", WorkerModel: "my-model"}}
	if !reflect.DeepEqual(saved.Profiles, map[string]TaskRoutingProfile{TaskRoutingDefaultProfile: want}) {
		t.Errorf("saved profile changed on load: %+v", saved.Profiles)
	}
}
