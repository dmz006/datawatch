package sessionfacts

import (
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Design piece 66, task 4: done is decided from facts alone; the completion line ends any unended state, as WaitAdopted does today.
func TestDoneFromFacts(t *testing.T) {
	lost := errors.New("the daemon restarted and the terminal was gone")
	line := Mark{Set: true, Source: SourceScreenBackup}
	cases := []struct {
		name  string
		state StateFact
		want  Verdict
		why   string
	}{
		{"complete", StateFact{Word: "complete"}, EndedWell, "complete"},
		{"failed", StateFact{Word: "failed"}, EndedBadly, "failed"},
		{"failed and lost", StateFact{Word: "failed", Lost: LostMark{Mark: Mark{Set: true, Source: SourceRecord}, Reason: lost}}, EndedBadly, lost.Error()},
		{"killed", StateFact{Word: "killed"}, EndedBadly, "killed"},
		{"failed with the line seen", StateFact{Word: "failed", CompletionLine: line}, EndedBadly, "failed"},
		{"waiting for input with the line seen", StateFact{Word: "waiting_input", CompletionLine: line}, EndedWell, "completion line"},
		{"running with the line seen", StateFact{Word: "running", CompletionLine: line}, EndedWell, "completion line"},
		{"rate limited with the line seen", StateFact{Word: "rate_limited", CompletionLine: line}, EndedWell, "completion line"},
		{"stalled with the line seen", StateFact{Word: "stalled", CompletionLine: line}, EndedWell, "completion line"},
		{"running", StateFact{Word: "running"}, NotDone, "running"},
		{"waiting for input", StateFact{Word: "waiting_input"}, NotDone, "waiting_input"},
		{"rate limited", StateFact{Word: "rate_limited"}, NotDone, "rate_limited"},
		{"stalled", StateFact{Word: "stalled"}, NotDone, "stalled"},
		{"finish signalled and still running", StateFact{Word: "running", FinishSignalled: Mark{Set: true, Source: SourceFinishSignal}}, NotDone, "running"},
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, why := Done(Facts{State: c.state}, now)
			if got != c.want {
				t.Errorf("verdict = %v, want %v (%s)", got, c.want, why)
			}
			if !strings.Contains(why, c.why) {
				t.Errorf("why = %q, want it to say %q", why, c.why)
			}
		})
	}
}

// Design piece 66: the one start request carries everything a worker start posts today.
func TestStartRequestHasAPlaceForEveryPostedField(t *testing.T) {
	places := map[string]string{
		"task":                      "Task",
		"project_dir":               "Area.Place.Path",
		"project_profile":           "Resource.ProjectProfile",
		"backend":                   "Resource.Backend",
		"name":                      "Name",
		"effort":                    "Resource.Effort",
		"permission_mode":           "Resource.PermissionMode",
		"model":                     "Resource.Model",
		"thinking_level":            "Resource.ThinkingLevel",
		"lsp_language":              "Resource.LSPLanguage",
		"one_shot":                  "OneShot",
		"prd_id":                    "Work.AutomatonID",
		"task_id":                   "Work.TaskID",
		"story_id":                  "Work.StoryID",
		"scrub_tmux_env":            "Env.ScrubTmux",
		"automaton_id":              "Work.AutomatonID",
		"spend_role":                "Role",
		"write_scope":               "WriteScope",
		"compute_node":              "Resource.Node",
		"compute_node_advisory":     "Resource.NodeAdvisory",
		"task_title":                "TaskTitle",
		"claude_effort":             "Resource.ClaudeEffort",
		"worker_profile":            "Resource.WorkerProfile",
		"git":                       "Git",
		"require_existing_worktree": "RequireExistingWorktree",
	}
	for key, path := range places {
		typ := reflect.TypeOf(StartRequest{})
		for _, name := range strings.Split(path, ".") {
			f, ok := typ.FieldByName(name)
			if !ok {
				t.Errorf("posted key %q has no field %s", key, path)
				break
			}
			typ = f.Type
		}
	}
}

// Design piece 66: core code imports these types, so they may pull in nothing else of datawatch.
func TestSessionFactsImports(t *testing.T) {
	const module = "github.com/dmz006/datawatch/"
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, file := range files {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(path, module) {
				got[strings.TrimPrefix(path, module)] = true
			}
		}
	}
	want := map[string]bool{"internal/workarea": true, "internal/whois": true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("datawatch imports = %v, want %v", got, want)
	}
}

// Design piece 66 step 9: six facts, each with the name of its source.
func TestEveryFactNamesItsSource(t *testing.T) {
	facts := reflect.TypeOf(Facts{})
	if facts.NumField() != 6 {
		t.Fatalf("facts = %d, want 6", facts.NumField())
	}
	for i := 0; i < facts.NumField(); i++ {
		f, ok := facts.Field(i).Type.FieldByName("Source")
		if !ok || f.Type != reflect.TypeOf(SourceRecord) {
			t.Errorf("fact %s names no source", facts.Field(i).Name)
		}
	}
}

// Design piece 66: a worker start posts the profile as an object, and an applied empty one as {}.
func TestWorkerProfileHoldsThePostedObject(t *testing.T) {
	for _, posted := range []string{`{}`, `{"name":"reviewer"}`} {
		var r Resource
		if err := json.Unmarshal([]byte(`{"WorkerProfile":`+posted+`}`), &r); err != nil {
			t.Fatalf("%s: %v", posted, err)
		}
		if got, err := json.Marshal(r.WorkerProfile); err != nil || string(got) != posted {
			t.Fatalf("profile = %s %v, want %s", got, err, posted)
		}
	}
}
