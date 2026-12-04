package supervisorloop

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

type openReqRecorder struct {
	asked *[]string
	lines []OpenRequestLine
	err   error
}

func (f openReqRecorder) OpenRequests(project string) ([]OpenRequestLine, error) {
	*f.asked = append(*f.asked, project)
	return f.lines, f.err
}

// Source: docs/howto/requests.md, "Who gets it", and docs/howto/supervisor-fresh-sessions.md, "The three layers" (open requests in the handover).
func TestHandoverAsksForThisProjectAndKeepsWhatItWasTold(t *testing.T) {
	lines := []OpenRequestLine{{ID: "r-2", Kind: "wake", State: "waiting"}, {ID: "r-1", Kind: "bug", State: "taken", Reason: "no-holder"}}
	for _, tc := range []struct {
		name    string
		project string
		lines   []OpenRequestLine
		err     error
		want    OpenRequestSection
	}{
		{name: "alpha", project: "alpha", lines: lines, want: OpenRequestSection{Lines: lines}},
		{name: "beta", project: "beta", lines: lines[:1], want: OpenRequestSection{Lines: lines[:1]}},
		{name: "none open", project: "alpha", want: OpenRequestSection{}},
		{name: "cannot read", project: "alpha", lines: lines, err: errors.New("vault down"), want: OpenRequestSection{CannotTell: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var asked []string
			a := newAssembler()
			a.Requests = openReqRecorder{asked: &asked, lines: tc.lines, err: tc.err}
			h, err := a.AssembleHandover(tc.project)
			if err != nil {
				t.Fatal(err)
			}
			if want := []string{tc.project}; !reflect.DeepEqual(asked, want) {
				t.Fatalf("source asked for %v, want %v", asked, want)
			}
			if h.OpenRequests == nil || !reflect.DeepEqual(*h.OpenRequests, tc.want) {
				t.Fatalf("section = %+v, want %+v", h.OpenRequests, tc.want)
			}
		})
	}
}

func TestHandoverOpenRequestSectionExactText(t *testing.T) {
	const head = "# Supervisor handover: alpha\nAssembled: 2026-01-02T03:04:05Z\n\n" +
		"## Build context\n- Profile: sup\n- Tool servers: datawatch\n- Project directory: /d\n- Model: m\n\n"
	const tail = "## Rules\n## Direction\n\n\n## Ending the pass\n" +
		"When the pass is done, print DATAWATCH_COMPLETE: followed by a one-line summary as your very last line. " +
		"The daemon ends the session when it sees that line, so do not wait for anything after it.\n"
	const title = "## Open requests for this role\n"
	many := func(n int) (lines []OpenRequestLine, text string) {
		for i := 1; i <= n; i++ {
			lines = append(lines, OpenRequestLine{ID: fmt.Sprintf("r-%d", i), Kind: "k", State: "s"})
			if i <= 40 {
				text += fmt.Sprintf("- r-%d k s\n", i)
			}
		}
		return lines, text
	}
	l40, t40 := many(40)
	l41, t41 := many(41)
	l47, t47 := many(47)
	for _, tc := range []struct {
		name    string
		section *OpenRequestSection
		want    string
	}{
		{"no source", nil, ""},
		{"none open", &OpenRequestSection{}, title + "None.\n\n"},
		{"empty list", &OpenRequestSection{Lines: []OpenRequestLine{}}, title + "None.\n\n"},
		{"cannot tell", &OpenRequestSection{CannotTell: true, Lines: l40}, title + "Open requests could not be read: cannot tell what is open.\n\n"},
		{"fields in order", &OpenRequestSection{Lines: []OpenRequestLine{
			{ID: "r-2", Kind: "wake", State: "waiting"},
			{ID: "r-1", Kind: "bug", State: "taken", Reason: "no-holder"},
		}}, title + "- r-2 wake waiting\n- r-1 bug taken no-holder\n\n"},
		{"forty", &OpenRequestSection{Lines: l40}, title + t40 + "\n"},
		{"forty one", &OpenRequestSection{Lines: l41}, title + t41 + "- and 1 more: list the requests for the rest\n\n"},
		{"forty seven", &OpenRequestSection{Lines: l47}, title + t47 + "- and 7 more: list the requests for the rest\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := Handover{
				Project: "alpha", AssembledAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
				Build:        BuildContext{Profile: "sup", ToolServers: []string{"datawatch"}, ProjectDir: "/d", Model: "m"},
				OpenRequests: tc.section,
			}
			if got, want := h.Render(), head+tc.want+tail; got != want {
				t.Fatalf("handover =\n%q\nwant\n%q", got, want)
			}
		})
	}
}

func TestHandoverSizeBoundKeepsTheOpenRequests(t *testing.T) {
	h := Handover{
		Project:      "alpha",
		Build:        BuildContext{Model: strings.Repeat("m", 100)},
		Rules:        RulesLayer{DefaultPack: strings.Repeat("rule\n", 4000), ProjectPack: strings.Repeat("pack\n", 4000)},
		Direction:    DirectionLayer{Plans: []PlanDirection{{Title: "p", Goal: strings.Repeat("goal\n", 4000)}}},
		OpenRequests: &OpenRequestSection{Lines: []OpenRequestLine{{ID: "r-keep", Kind: "bug", State: "waiting"}}},
	}
	h.Rules.RulesFilePath = "/d/AGENT.md"
	for i := 0; i < 80; i++ {
		h.Rules.RulesHeadings = append(h.Rules.RulesHeadings, "## "+strings.Repeat("h", 117))
	}
	out := h.Render()
	if !strings.Contains(out, "[truncated: handover bound]") {
		t.Fatalf("the test no longer reaches the size bound: %d bytes", len(out))
	}
	if !strings.Contains(out, "\n## Open requests for this role\n- r-keep bug waiting\n\n## Rules\n") {
		t.Fatal("the size bound removed the open requests")
	}
}
