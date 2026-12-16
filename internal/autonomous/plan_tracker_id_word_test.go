package autonomous

import (
	"strings"
	"testing"
)

// Source: portability audit row autonomous-015; a tracker id is a whole word, "BL" plus digits.
func TestPlanStructureTrackerIDMatchesWholeWordsOnly(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"BL124: fix the retry loop", "BL124"},
		{"bl9", "bl9"},
		{"fix after BL7", "BL7"},
		{"patch_bl9_step.sh", "bl9"},
		{"patch-Bl31-step.sh", "Bl31"},
		{"out/bl5.txt", "bl5"},
		{"rename tbl2 before bl8", "bl8"},
		{"Refactor rebl124 handling", ""},
		{"migrate tbl2", ""},
		{"ssbl1.json", ""},
		{"9bl3.txt", ""},
		{"ébl3 report", ""},
		{"bl64encoder.go", ""},
		{"BL42Thing.go", ""},
		{"bl7é.md", ""},
		{"٣bl3.txt", ""},
		{"bl3٣.txt", ""},
	}
	places := []struct {
		place string
		plan  func(name string) Story
	}{
		{"story title", func(n string) Story {
			return Story{ID: "s1", Title: n}
		}},
		{"task title", func(n string) Story {
			return Story{ID: "s1", Title: "One", Tasks: []Task{{ID: "t1", Title: n}}}
		}},
		{"task generated file", func(n string) Story {
			return Story{ID: "s1", Title: "One", Tasks: []Task{{ID: "t1", Title: "Plain", FilesGenerated: []string{n}}}}
		}},
		{"story generated file", func(n string) Story {
			return Story{ID: "s1", Title: "One", FilesGenerated: []string{n}, Tasks: []Task{{ID: "t1", Title: "Plain"}}}
		}},
	}
	for _, p := range places {
		for _, c := range cases {
			t.Run(p.place+"/"+c.name, func(t *testing.T) {
				var got []string
				for _, f := range CheckPlanStructure(&PRD{}, []Story{p.plan(c.name)}).Findings {
					if f.Kind == FindingTrackerIDInName {
						got = append(got, f.Detail)
					}
				}
				if c.want == "" {
					if len(got) != 0 {
						t.Fatalf("%q was flagged: %q", c.name, got)
					}
					return
				}
				if len(got) != 1 || !strings.Contains(got[0], "contains tracker id "+c.want+";") {
					t.Fatalf("%q: want one finding naming exactly %s, got %q", c.name, c.want, got)
				}
			})
		}
	}
}

// Source: portability audit row autonomous-015; the user's project may have no AGENT.md to cite.
func TestPlanStructureTrackerIDMessageCitesNoFile(t *testing.T) {
	stories := []Story{{ID: "s1", Title: "BL3 cleanup", Tasks: []Task{{ID: "t1", Title: "BL4 retry"}}}}
	want := map[string]string{
		"":   `story s1 title "BL3 cleanup" contains tracker id BL3; name by what it does, not by its tracker id`,
		"t1": `task t1 name "BL4 retry" contains tracker id BL4; name by what it does, not by its tracker id`,
	}
	seen := 0
	for _, f := range CheckPlanStructure(&PRD{}, stories).Findings {
		if f.Kind != FindingTrackerIDInName {
			continue
		}
		seen++
		if f.Detail != want[f.TaskID] {
			t.Errorf("detail = %q, want %q", f.Detail, want[f.TaskID])
		}
	}
	if seen != 2 {
		t.Fatalf("got %d tracker-id findings, want 2", seen)
	}
}
