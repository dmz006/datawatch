package autonomous

import (
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// Every built-in planner template must map to a known task type, and the
// shipped default routing profile must have a row for it and validate.
func TestDefaultRoutingTableCoversEveryPlannerTemplate(t *testing.T) {
	def := config.DefaultTaskRouting()
	prof := def.Profiles[config.TaskRoutingDefaultProfile]
	for _, tpl := range BuiltInTaskTemplates() {
		tt, ok := templateTaskTypes[tpl.ID]
		if !ok {
			t.Errorf("template %q has no task type in templateTaskTypes", tpl.ID)
			continue
		}
		if !config.IsTaskRoutingTaskType(tt) {
			t.Errorf("template %q maps to unknown task type %q", tpl.ID, tt)
		}
		if _, ok := prof[tt]; !ok {
			t.Errorf("default routing profile has no row for %q (template %q)", tt, tpl.ID)
		}
	}
	if errs := config.ValidateTaskRouting(def, config.TaskRoutingChecks{}); len(errs) != 0 {
		t.Errorf("shipped default table does not validate: %v", errs)
	}
}

// Source: docs/howto/automata-task-routing.md, "The shipped defaults": a task of any type uses the normal worker
func TestShippedTaskRoutingSendsEachTaskTypeToTheNormalWorker(t *testing.T) {
	marked := func(templateID string) Task { return Task{Spec: TaskTemplateMarkerPrefix + templateID + ")"} }
	tasks := map[string]Task{
		config.TaskTypeDocsSet:             {Title: "Update the how-to docs"},
		config.TaskTypeChangelogEntry:      marked(TemplateChangelogEntry),
		config.TaskTypeParityIssueDraft:    marked(TemplateParityIssueDraft),
		config.TaskTypeBoundedLoadStep:     {Title: "Run a soak"},
		config.TaskTypeVersionNote:         marked(TemplateVersionBumpLeftToMerge),
		config.TaskTypeLocaleStrings:       {Title: "Add translations"},
		config.TaskTypeTests:               {Title: "Write unit tests"},
		config.TaskTypeFormattingCleanup:   {Title: "Run gofmt"},
		config.TaskTypeUICode:              {Title: "Change the frontend"},
		config.TaskTypeDaemonBackendCode:   {Title: "Implement the engine"},
		config.TaskTypeMCPAPISurface:       {Title: "Add an endpoint"},
		config.TaskTypeMergeConflictRepair: {Title: "Resolve the conflicts"},
		config.TaskTypeFinalGate:           {Kind: TaskKindFinalGate},
		config.TaskTypeReviewRepair:        {Title: "Fix review findings"},
	}
	for _, taskType := range config.TaskRoutingTaskTypes() {
		t.Run(taskType, func(t *testing.T) {
			task, ok := tasks[taskType]
			if !ok {
				t.Fatalf("no sample task for task type %q", taskType)
			}
			cfg := DefaultConfig()
			cfg.TaskRouting = config.TaskRoutingConfig{Enabled: true}
			m, err := NewManager(t.TempDir(), cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			m.SetTaskRoutingBackendCheck(func(string) bool { return false })
			task.ID, task.Status = "t1", TaskPending
			prd := &PRD{ID: "p1", Story: []Story{{ID: "s1", Tasks: []Task{task}}}}
			st := &prd.Story[0]
			got := &st.Tasks[0]
			dec := m.ApplyTaskRouting(prd, got)
			if dec.TaskType != taskType || dec.Row != taskType {
				t.Fatalf("classified %q, row %q; want both %q", dec.TaskType, dec.Row, taskType)
			}
			if dec.Applied || dec.Reason != taskRoutingReasonEmptyRow {
				t.Errorf("applied=%v reason=%q; want not applied, %q", dec.Applied, dec.Reason, taskRoutingReasonEmptyRow)
			}
			if got.Effort != "" || got.VerificationBackend != "" || got.VerificationModel != "" {
				t.Errorf("the shipped row wrote onto the task: %+v", got)
			}
			if b, model, src := resolveTaskExecutionLLM(got, st, prd, nil, "normal-worker"); b != "normal-worker" || model != "" || src != ExecutorSourceGlobal {
				t.Errorf("task resolves to %q/%q (%s); want the normal worker", b, model, src)
			}
		})
	}
}
