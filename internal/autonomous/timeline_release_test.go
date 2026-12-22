package autonomous

import (
	"strings"
	"testing"
	"time"
)

// Source: docs/howto/automata-timeline.md, release plans filter.

// A project with none of a plan's Automata gets no heading for it.
func wantTwoHeadings(t *testing.T, out string) {
	t.Helper()
	if n := strings.Count(out, "Release plan:"); n != 2 {
		t.Fatalf("%d headings, want 2:\n%s", n, out)
	}
}

func timelineReleaseResult() TimelineResult {
	auto := func(id, title string) TimelineAutomaton {
		return TimelineAutomaton{ID: id, Title: title, Status: "running", Kind: "feature", Stages: []TimelineStage{}}
	}
	return TimelineResult{
		Today: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC),
		Projects: []TimelineProject{
			{Project: "/p/one", Automata: []TimelineAutomaton{auto("a", "Loose one"), auto("b", "Held early"), auto("c", "Held late")}},
			{Project: "/p/two", Automata: []TimelineAutomaton{auto("d", "Other project")}},
			{Project: "/p/three", Automata: []TimelineAutomaton{auto("e", "Nothing held")}},
		},
		ReleasePlans: []TimelineReleasePlan{
			{ID: "r1", Title: "Release ten", Release: "10.0", AutomatonIDs: []string{"b", "c", "d"}},
		},
	}
}

func wantOrder(t *testing.T, out string, parts ...string) {
	t.Helper()
	at := 0
	for _, p := range parts {
		i := strings.Index(out[at:], p)
		if i < 0 {
			t.Fatalf("%q missing or out of order in:\n%s", p, out)
		}
		at += i + len(p)
	}
}

func TestTimelineReleaseBarsGroupUnderTheHeading(t *testing.T) {
	out := RenderTimelineBars(timelineReleaseResult())
	wantOrder(t, out, "/p/one\n", "  Release plan: Release ten (10.0)\n", "    Held early (", "    Held late (",
		"\n  Loose one (", "/p/two\n", "  Release plan: Release ten (10.0)\n", "    Other project (", "/p/three\n  Nothing held (")
	wantTwoHeadings(t, out)
}

func TestTimelineReleaseSummaryGroupsUnderTheHeading(t *testing.T) {
	out := RenderTimelineSummary(timelineReleaseResult())
	wantOrder(t, out, "Release plan: Release ten (10.0)\n", "  Held early (", "  Held late (", "\nLoose one (",
		"Release plan: Release ten (10.0)\n", "  Other project (", "\nNothing held (")
	wantTwoHeadings(t, out)
}

func TestTimelineReleaseHeadingWithoutARelease(t *testing.T) {
	res := timelineReleaseResult()
	res.ReleasePlans[0].Release = ""
	wantOrder(t, RenderTimelineSummary(res), "Release plan: Release ten\n")
}

func TestTimelineReleaseNoPlansDrawsAsBefore(t *testing.T) {
	with := timelineReleaseResult()
	with.ReleasePlans = []TimelineReleasePlan{}
	without := timelineReleaseResult()
	without.ReleasePlans = nil
	if RenderTimelineBars(with) != RenderTimelineBars(without) || RenderTimelineSummary(with) != RenderTimelineSummary(without) {
		t.Error("an empty plan list changed the text")
	}
	if strings.Contains(RenderTimelineSummary(without), "Release plan") {
		t.Error("a heading with no plan")
	}
}
