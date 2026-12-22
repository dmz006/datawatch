package autonomous

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/packs"
)

// Source: docs/howto/packs.md, "Resolution takes the first level that defines the input: Automaton, then project, then global".
func TestDaemonTaskInputsReadStoredValuesInOrder(t *testing.T) {
	pack := &packs.Pack{Inputs: []packs.Input{
		{Name: "branch", Default: "main"},
		{Name: "token", Secret: true},
	}}
	type levels struct{ automaton, project, global map[string]string }
	const plain = "plain-value-4711"
	rows := []struct {
		name          string
		stored        levels
		branch, token string
	}{
		{name: "global only", stored: levels{global: map[string]string{"branch": "g"}}, branch: "g", token: "***"},
		{name: "project beats global", stored: levels{
			project: map[string]string{"branch": "p"}, global: map[string]string{"branch": "g"}}, branch: "p", token: "***"},
		{name: "automaton beats both", stored: levels{
			automaton: map[string]string{"branch": "a"}, project: map[string]string{"branch": "p"},
			global: map[string]string{"branch": "g"}}, branch: "a", token: "***"},
		{name: "nothing stored", branch: "main", token: "***"},
		{name: "secret reference kept", stored: levels{global: map[string]string{"token": "${secret:GH}"}},
			branch: "main", token: "${secret:GH}"},
		{name: "secret plain value masked", stored: levels{global: map[string]string{"token": plain}},
			branch: "main", token: "***"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			m := &Manager{}
			var askedID, askedDir string
			m.SetPackInputsReader(func(id, dir string) (map[string]string, map[string]string, map[string]string) {
				askedID, askedDir = id, dir
				return row.stored.automaton, row.stored.project, row.stored.global
			})
			stories := []Story{{Tasks: []Task{{ID: "d", DaemonRun: true}, {ID: "w"}}}}
			m.recordStoredTaskInputs(&PRD{ID: "pr-1", ProjectDir: "/p"}, pack, stories)

			got := stories[0].Tasks[0].PackInputs
			if got["branch"] != row.branch || got["token"] != row.token {
				t.Fatalf("pack inputs = %v, want branch %q token %q", got, row.branch, row.token)
			}
			if askedID != "pr-1" || askedDir != "/p" {
				t.Fatalf("reader asked for %q %q", askedID, askedDir)
			}
			if w := stories[0].Tasks[1].PackInputs; w != nil {
				t.Fatalf("worker task got inputs %v", w)
			}
			raw, err := json.Marshal(stories)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), plain) {
				t.Fatalf("plain secret on the task: %s", raw)
			}
		})
	}
}

// Source: docs/howto/packs.md, "The built-in pack declares no inputs".
func TestStoredTaskInputsDefaultToTheBuiltInPack(t *testing.T) {
	m := &Manager{}
	m.SetPackInputsReader(func(string, string) (map[string]string, map[string]string, map[string]string) {
		return nil, nil, map[string]string{"branch": "g"}
	})
	stories := []Story{{Tasks: []Task{{ID: "d", DaemonRun: true, PackInputs: map[string]string{"old": "v"}}}}}
	m.recordStoredTaskInputs(&PRD{ID: "pr-1"}, nil, stories)
	if got := stories[0].Tasks[0].PackInputs; len(got) != 0 {
		t.Fatalf("built-in pack inputs = %v, want none", got)
	}
}

// Source: pack inputs keep the declared defaults when no reader of stored values is wired.
func TestStoredTaskInputsWithoutReaderChangeNothing(t *testing.T) {
	stories := []Story{{Tasks: []Task{{ID: "d", DaemonRun: true, PackInputs: map[string]string{"branch": "main"}}}}}
	(&Manager{}).recordStoredTaskInputs(&PRD{ID: "pr-1"}, nil, stories)
	if got := stories[0].Tasks[0].PackInputs; got["branch"] != "main" {
		t.Fatalf("pack inputs = %v", got)
	}
}
