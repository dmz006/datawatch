package autonomous

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// Source of every test here: question q-18edb8a89f6b5c5301f2, answer A: "A mark only datawatch can set
// on its own added tasks; the check skips the missing-script and unresolved-file findings for marked
// tasks only; editing a marked task removes the mark".

const markCleanPlan = `{"title":"t","stories":[{"title":"one story","tasks":[{"title":"Add one small file","spec":"Add one small file. Write the verification script to .datawatch/verify/add-file.sh","files":["scratch.txt"],"files_generated":["scratch.txt",".datawatch/verify/add-file.sh"],"verification_script":".datawatch/verify/add-file.sh"}]}]}`

func markManager(t *testing.T, dir, plan string) *Manager {
	t.Helper()
	cfg := DefaultConfig()
	cfg.DecomposeLint = config.DefaultDecomposeLint()
	cfg.TaskTemplates = config.DefaultTaskTemplates()
	m, err := NewManager(dir, cfg, func(DecomposeRequest) (string, error) { return plan, nil })
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func markDecompose(t *testing.T, m *Manager, spec string) *PRD {
	t.Helper()
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, ".datawatch", "verify"), 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := m.CreatePRD(spec, proj, "claude-code", "", EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Decompose(d.ID)
	if err != nil {
		t.Fatalf("decompose: %v", err)
	}
	return p
}

func markTask(t *testing.T, p *PRD, suffix string) Task {
	t.Helper()
	for _, s := range p.Story {
		for _, k := range s.Tasks {
			if strings.HasSuffix(k.ID, suffix) {
				return k
			}
		}
	}
	t.Fatalf("no task %q in %s", suffix, p.ID)
	return Task{}
}

func markStored(t *testing.T, m *Manager, prdID, taskID string) Task {
	t.Helper()
	p, ok := m.Store().GetPRD(prdID)
	if !ok {
		t.Fatalf("no prd %s", prdID)
	}
	return markTask(t, p, taskID)
}

func markFindings(f []StructuralFinding, taskID string) map[string]bool {
	out := map[string]bool{}
	for _, x := range f {
		if x.TaskID == taskID {
			out[x.Kind] = true
		}
	}
	return out
}

func TestCleanPlanApprovesWithDefaultSettings(t *testing.T) {
	for _, spec := range []string{"smoke probe — autonomous run lifecycle", "phase3 smoke probe — touch internal/foo.go", "Add a greeting file"} {
		m := markManager(t, t.TempDir(), markCleanPlan)
		p := markDecompose(t, m, spec)
		if _, err := m.Approve(p.ID, "operator", ""); err != nil {
			t.Errorf("%q: clean plan refused: %v\nfindings: %+v", spec, err, p.PlanCoverage.Findings)
			continue
		}
		for _, id := range []string{"-tpl-docs_set", "-tpl-final_gate"} {
			if !markTask(t, p, id).DaemonAdded {
				t.Errorf("%q: appended task %s carries no mark", spec, id)
			}
		}
		for _, s := range p.Story {
			for _, k := range s.Tasks {
				if !strings.Contains(k.ID, "-tpl-") && k.DaemonAdded {
					t.Errorf("planner task %s carries the mark", k.ID)
				}
			}
		}
	}
}

// A planner cannot claim the mark, and an id containing -tpl- gains nothing from it.
func TestPlannerCannotForgeDaemonAddedMark(t *testing.T) {
	plan := `{"title":"t","stories":[{"title":"one story","tasks":[{"id":"x-tpl-docs_set","daemon_added":true,"title":"Write the parser","spec":"Read internal/nothere/parser.go and explain it"}]}]}`
	m := markManager(t, t.TempDir(), plan)
	p := markDecompose(t, m, "Explain the parser")
	k := markTask(t, p, "x-tpl-docs_set")
	if k.DaemonAdded {
		t.Error("planner output set the mark")
	}
	got := markFindings(p.PlanCoverage.Findings, k.ID)
	if !got[FindingMissingVerification] || !got[FindingUnresolvedFile] {
		t.Errorf("forged task findings = %v, want missing_verification and unresolved_file", got)
	}
	if _, err := m.Approve(p.ID, "operator", ""); err == nil {
		t.Error("plan with a forged mark was approved")
	}
}

// Only the two named findings are skipped: a marked task's other findings stay.
func TestDaemonAddedMarkSkipsNoOtherFinding(t *testing.T) {
	stories := []Story{{ID: "s", Tasks: []Task{{ID: "a", Title: "x", Spec: "read internal/nothere.go", DaemonAdded: true,
		DependsOn: []string{"ghost"}, VerificationScript: "go test ./..."}}}}
	got := markFindings(CheckPlanStructure(&PRD{ProjectDir: t.TempDir()}, stories).Findings, "a")
	if got[FindingUnresolvedFile] || got[FindingMissingVerification] {
		t.Errorf("marked task still reports a skipped kind: %v", got)
	}
	if !got[FindingDanglingDependsOn] || len(got) < 2 {
		t.Errorf("marked task lost another finding: %v", got)
	}
}

func TestEditingMarkedTaskRemovesMark(t *testing.T) {
	edits := map[string]func(m *Manager, prdID, taskID string) error{
		"edit spec": func(m *Manager, p, k string) error {
			_, err := m.EditTaskSpec(p, k, "Update internal/nothere/other.go", "operator")
			return err
		},
		"edit read_only": func(m *Manager, p, k string) error {
			ro := true
			_, err := m.EditTask(p, k, "", &ro, "", "", "", "operator")
			return err
		},
		"set files": func(m *Manager, p, k string) error {
			_, err := m.SetTaskFiles(p, k, []string{"docs/x.md"}, "operator")
			return err
		},
		"held task retry with a new spec": func(m *Manager, p, k string) error {
			m.Store().MutatePRD(p, func(prd *PRD) bool { prd.Status = PRDBlocked; return true })
			m.Store().MutateTask(k, func(tk *Task) { tk.Status = TaskReviewNeeded })
			_, err := m.ResolveTaskReview(p, k, ReviewResolution{Action: reviewActionRetry, Spec: "Update internal/nothere/other.go"}, "operator")
			return err
		},
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			m := markManager(t, t.TempDir(), markCleanPlan)
			p := markDecompose(t, m, "Add a greeting file")
			id := markTask(t, p, "-tpl-docs_set").ID
			if !markStored(t, m, p.ID, id).DaemonAdded {
				t.Fatal("appended task carries no mark before the edit")
			}
			if err := edit(m, p.ID, id); err != nil {
				t.Fatal(err)
			}
			if markStored(t, m, p.ID, id).DaemonAdded {
				t.Fatal("edited task kept the mark")
			}
			after, _ := m.Store().GetPRD(p.ID)
			got := markFindings(CheckPlanStructure(after, after.Story).Findings, id)
			if !got[FindingMissingVerification] {
				t.Errorf("plan check does not report the edited task again: %v", got)
			}
		})
	}
}

func TestAddedTaskAndWorkerSettingsNeverMakeTheMark(t *testing.T) {
	m := markManager(t, t.TempDir(), markCleanPlan)
	p := markDecompose(t, m, "Add a greeting file")
	story := p.Story[0].ID
	if _, err := m.AddTask(p.ID, story, "Mine x-tpl-docs_set", "template:docs_set do it", "operator", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddTaskReadOnly(p.ID, story, "Mine too", "template:final_gate look", "operator", nil, true, ""); err != nil {
		t.Fatal(err)
	}
	p, _ = m.Store().GetPRD(p.ID)
	for _, k := range p.Story[0].Tasks {
		if strings.HasPrefix(k.Title, "Mine") && k.DaemonAdded {
			t.Errorf("added task %q carries the mark", k.Title)
		}
	}
	// Choosing a worker is not an edit of what the task says.
	id := markTask(t, p, "-tpl-docs_set").ID
	if _, _, err := m.SetTaskLLM(p.ID, id, "claude-code", "", "", "operator"); err != nil {
		t.Fatal(err)
	}
	if !markStored(t, m, p.ID, id).DaemonAdded {
		t.Error("choosing the task's LLM removed the mark")
	}
}

func TestCopiesOfAPlanDropTheMark(t *testing.T) {
	m := markManager(t, t.TempDir(), markCleanPlan)
	p := markDecompose(t, m, "Add a greeting file")
	m.Store().WithLock(func() { p.IsTemplate = true })
	n, err := m.InstantiateTemplate(p.ID, nil, "operator")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range n.Story {
		for _, k := range s.Tasks {
			if k.DaemonAdded {
				t.Errorf("instantiated task %s carries the mark", k.ID)
			}
		}
	}
	if !markTask(t, p, "-tpl-docs_set").DaemonAdded {
		t.Error("instantiating changed the source plan")
	}
	tmpl, err := m.CloneToTemplate(p.ID, "d", "operator")
	if err != nil {
		t.Fatal(err)
	}
	d, err := m.InstantiateFromTemplateStore(tmpl.ID, nil, t.TempDir(), "claude-code", EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Story) != 0 {
		t.Errorf("template store copy carries %d stories", len(d.Story))
	}
}

func TestDaemonAddedMarkSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	m := markManager(t, dir, markCleanPlan)
	p := markDecompose(t, m, "Add a greeting file")
	id := markTask(t, p, "-tpl-final_gate").ID
	again := markManager(t, dir, markCleanPlan)
	if !markStored(t, again, p.ID, id).DaemonAdded {
		t.Fatal("mark lost on reload")
	}
	if _, err := again.Approve(p.ID, "operator", ""); err != nil {
		t.Errorf("approve after restart: %v", err)
	}
}
