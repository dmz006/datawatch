package autonomous

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// projectWithPaths makes a project folder holding the given entries; a name
// ending in "/" is a folder, any other a file.
func projectWithPaths(t *testing.T, entries ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, e := range entries {
		p := filepath.Join(dir, filepath.FromSlash(e))
		if strings.HasSuffix(e, "/") {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func appliedTemplateIDs(t *testing.T, projectDir string, cfg *config.Config) []string {
	t.Helper()
	_, applied := ApplyTaskTemplates([]Story{testTaskTemplateStory(t)}, "feature", projectDir, cfg)
	ids := []string{}
	for _, label := range applied {
		ids = append(ids, label[strings.LastIndex(label, "/")+1:])
	}
	sort.Strings(ids)
	return ids
}

// Design piece 12: a standard task is added only where the project has the place it writes.
func TestBuiltInTaskTemplatesFollowTheProjectsFiles(t *testing.T) {
	always := []string{TemplateBoundedLoadStep, TemplateFinalGate, TemplateVersionBumpLeftToMerge}
	cases := []struct {
		name string
		dir  func(t *testing.T) string
		more []string
	}{
		{"empty project", func(t *testing.T) string { return projectWithPaths(t) }, nil},
		{"changelog only", func(t *testing.T) string { return projectWithPaths(t, "CHANGELOG.md") }, []string{TemplateChangelogEntry}},
		{"docs folder only", func(t *testing.T) string { return projectWithPaths(t, "docs/") }, []string{TemplateDocsSet}},
		{"docs is a file", func(t *testing.T) string { return projectWithPaths(t, "docs") }, nil},
		{"parity folder", func(t *testing.T) string { return projectWithPaths(t, "docs/plans/parity-issues/") }, []string{TemplateDocsSet, TemplateParityIssueDraft}},
		{"parity path is a file", func(t *testing.T) string { return projectWithPaths(t, "docs/plans/parity-issues") }, []string{TemplateDocsSet}},
		{"all three", func(t *testing.T) string {
			return projectWithPaths(t, "CHANGELOG.md", "docs/plans/parity-issues/")
		}, []string{TemplateChangelogEntry, TemplateDocsSet, TemplateParityIssueDraft}},
		{"no folder known", func(t *testing.T) string { return "  " }, []string{TemplateChangelogEntry, TemplateDocsSet, TemplateParityIssueDraft}},
		{"folder not on this machine", func(t *testing.T) string { return filepath.Join(t.TempDir(), "gone") }, []string{TemplateChangelogEntry, TemplateDocsSet, TemplateParityIssueDraft}},
		{"project path is a file", func(t *testing.T) string {
			return filepath.Join(projectWithPaths(t, "f"), "f")
		}, []string{TemplateChangelogEntry, TemplateDocsSet, TemplateParityIssueDraft}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := append(append([]string{}, always...), tc.more...)
			sort.Strings(want)
			if got := appliedTemplateIDs(t, tc.dir(t), testTaskTemplateCfg()); !reflect.DeepEqual(got, want) {
				t.Errorf("applied = %v, want %v", got, want)
			}
		})
	}
}

// Design piece 12: the rule is derived from the template, so it holds for an operator's templates too.
func TestOperatorTaskTemplateFollowsItsFiles(t *testing.T) {
	cases := []struct {
		name    string
		def     config.TaskTemplateDef
		project []string
		added   bool
	}{
		{"file present", config.TaskTemplateDef{ID: "own", Files: "NOTES.md"}, []string{"NOTES.md"}, true},
		{"root file absent", config.TaskTemplateDef{ID: "own", Files: "NOTES.md"}, nil, false},
		{"new file in an existing folder", config.TaskTemplateDef{ID: "own", Files: "notes/new.md"}, []string{"notes/"}, true},
		{"new file in a missing folder", config.TaskTemplateDef{ID: "own", Files: "notes/new.md"}, nil, false},
		{"folder named whole", config.TaskTemplateDef{ID: "own", Files: "notes"}, []string{"notes/"}, true},
		{"slot after the folder, folder present", config.TaskTemplateDef{ID: "own", Files: "notes/{{feature}}.md"}, []string{"notes/"}, true},
		{"slot after the folder, folder missing", config.TaskTemplateDef{ID: "own", Files: "notes/{{feature}}.md"}, nil, false},
		{"glob after the folder, folder missing", config.TaskTemplateDef{ID: "own", Files: "notes/*.md"}, nil, false},
		{"glob after the folder, folder present", config.TaskTemplateDef{ID: "own", Files: "notes/*.md"}, []string{"notes/"}, true},
		{"slot in the first segment", config.TaskTemplateDef{ID: "own", Files: "notes-{{feature}}.md"}, nil, true},
		{"only a slot", config.TaskTemplateDef{ID: "own", Files: "{{files}}"}, nil, true},
		{"no files", config.TaskTemplateDef{ID: "own"}, nil, true},
		{"absolute path", config.TaskTemplateDef{ID: "own", Files: "/nowhere/at-all.md"}, nil, true},
		{"path above the project", config.TaskTemplateDef{ID: "own", Files: "../nowhere.md"}, nil, true},
		{"second of two present", config.TaskTemplateDef{ID: "own", Files: "A.md, B.md"}, []string{"B.md"}, true},
		{"neither of two present", config.TaskTemplateDef{ID: "own", Files: "A.md, B.md"}, nil, false},
		{"note kind", config.TaskTemplateDef{ID: "own", Kind: "note", Files: "NOTES.md"}, nil, true},
		{"final gate kind", config.TaskTemplateDef{ID: "own", Kind: TaskKindFinalGate, Files: "NOTES.md"}, nil, true},
		{"final gate id", config.TaskTemplateDef{ID: TemplateFinalGate, Files: "NOTES.md"}, nil, true},
		{"replaced docs template drops the built-in scope", config.TaskTemplateDef{ID: TemplateDocsSet, Files: "{{files}}"}, nil, true},
		{"replaced docs template uses its own files", config.TaskTemplateDef{ID: TemplateDocsSet, Files: "manual/index.md"}, []string{"docs/"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			def := tc.def
			def.Title, def.Spec = "Zebra upkeep", "Look after the zebras."
			cfg := testTaskTemplateCfg()
			cfg.Autonomous.TaskTemplates.Templates = []config.TaskTemplateDef{def}
			got := appliedTemplateIDs(t, projectWithPaths(t, tc.project...), cfg)
			found := false
			for _, id := range got {
				found = found || id == def.ID
			}
			if found != tc.added {
				t.Errorf("template %q added = %v, want %v (applied %v)", def.ID, found, tc.added, got)
			}
		})
	}
}

// Design piece 12: only an operator template with the same id replaces a built-in's place.
func TestBuiltInTaskTemplatePlacesSurviveOtherConfigs(t *testing.T) {
	want := []string{TemplateBoundedLoadStep, TemplateFinalGate, TemplateVersionBumpLeftToMerge}
	if got := appliedTemplateIDs(t, projectWithPaths(t), nil); !reflect.DeepEqual(got, want) {
		t.Errorf("no config: applied = %v, want %v", got, want)
	}
	cfg := testTaskTemplateCfg()
	cfg.Autonomous.TaskTemplates.Templates = []config.TaskTemplateDef{{ID: "own", Title: "Zebra upkeep", Spec: "Look after the zebras."}}
	want = []string{TemplateBoundedLoadStep, TemplateFinalGate, "own", TemplateVersionBumpLeftToMerge}
	sort.Strings(want)
	if got := appliedTemplateIDs(t, projectWithPaths(t), cfg); !reflect.DeepEqual(got, want) {
		t.Errorf("unrelated operator template: applied = %v, want %v", got, want)
	}
}

// Design piece 12: a skipped standard task is logged with the path the project lacks.
func TestSkippedTaskTemplatesLoggedOncePerPlanningRun(t *testing.T) {
	cases := []struct {
		name    string
		spec    string
		project []string
		enabled bool
		modes   map[string]string
		own     []config.TaskTemplateDef
		want    map[string]int
	}{
		{name: "empty project", spec: "add a health endpoint", enabled: true,
			want: map[string]int{"changelog_entry skipped: the project has no CHANGELOG.md": 1, "parity_issue_draft skipped: the project has no docs/plans/parity-issues": 1, "docs_set skipped: the project has no docs": 1}},
		{name: "all three present", spec: "add a health endpoint", project: []string{"CHANGELOG.md", "docs/plans/parity-issues/"}, enabled: true},
		{name: "templates disabled", spec: "add a health endpoint"},
		{name: "the first of two missing files is named", spec: "add a health endpoint", project: []string{"CHANGELOG.md", "docs/plans/parity-issues/"}, enabled: true,
			own:  []config.TaskTemplateDef{{ID: "own", Title: "Zebra upkeep", Files: "A.md, B.md"}},
			want: map[string]int{"own skipped: the project has no A.md": 1}},
		{name: "a final gate is never reported", spec: "add a health endpoint", project: []string{"CHANGELOG.md", "docs/plans/parity-issues/"}, enabled: true,
			own: []config.TaskTemplateDef{{ID: TemplateFinalGate, Title: "Final gate", Files: "NOTES.md"}}},
		{name: "a template switched off", spec: "add a health endpoint", enabled: true, modes: map[string]string{"changelog_entry": "off"},
			want: map[string]int{"parity_issue_draft skipped: the project has no docs/plans/parity-issues": 1, "docs_set skipped: the project has no docs": 1}},
		{name: "merge-only spec", spec: "Merge the finished branch feature/login into main.", enabled: true,
			want: map[string]int{"changelog_entry skipped: the project has no CHANGELOG.md": 1, "parity_issue_draft skipped: the project has no docs/plans/parity-issues": 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.DecomposeLint = config.DecomposeLintConfig{Mode: config.DecomposeLintModeEnforce, MaxRetries: 2}
			cfg.TaskTemplates = config.TaskTemplatesConfig{Enabled: tc.enabled, Mode: tc.modes, Templates: tc.own}
			calls := 0
			m, err := NewManager(t.TempDir(), cfg, func(DecomposeRequest) (string, error) {
				calls++
				return decomposeLintHookBadPlanJSON, nil
			})
			if err != nil {
				t.Fatalf("NewManager: %v", err)
			}
			prd, err := m.CreatePRD(tc.spec, projectWithPaths(t, tc.project...), "", "", "")
			if err != nil {
				t.Fatalf("CreatePRD: %v", err)
			}
			var buf bytes.Buffer
			old := log.Writer()
			log.SetOutput(&buf)
			_, derr := m.Decompose(prd.ID)
			log.SetOutput(old)
			if derr != nil {
				t.Fatalf("Decompose: %v", derr)
			}
			if calls != 3 {
				t.Fatalf("decompose calls = %d, want 3 so the templates were applied more than once", calls)
			}
			got := map[string]int{}
			for _, line := range strings.Split(buf.String(), "\n") {
				_, rest, ok := strings.Cut(line, "prd="+prd.ID+" task template ")
				if ok {
					got[rest]++
				}
			}
			want := tc.want
			if want == nil {
				want = map[string]int{}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("skip lines = %v, want %v\nlog:\n%s", got, want, buf.String())
			}
		})
	}
}
