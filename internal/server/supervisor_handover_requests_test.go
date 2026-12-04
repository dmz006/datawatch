package server

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/supervisorloop"
)

type handoverRequests struct {
	lines []supervisorloop.OpenRequestLine
	err   error
	asked []string
}

func (f *handoverRequests) OpenRequests(project string) ([]supervisorloop.OpenRequestLine, error) {
	f.asked = append(f.asked, project)
	return f.lines, f.err
}

func handoverDeps(src supervisorloop.OpenRequestSource) *SupervisorSetupDeps {
	return &SupervisorSetupDeps{
		Session: setupSession{}, Rules: setupRules{}, Plans: setupPlans{},
		Clock:    &setupClock{t: time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)},
		Requests: src,
	}
}

// Source: docs/howto/requests.md, "Who gets it", and docs/howto/supervisor-fresh-sessions.md, "The three layers" (open requests in the handover).
func TestSupervisorSpawnTaskListsOpenRequests(t *testing.T) {
	src := &handoverRequests{lines: []supervisorloop.OpenRequestLine{
		{ID: "req-1", Kind: "operator_ask", State: "waiting", Reason: "needs_answer"},
		{ID: "req-2", Kind: "approval", State: "open"},
	}}
	task, _, err := handoverDeps(src).SpawnTask("demo", "claude-sonnet-5-5", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(src.asked) != 1 || src.asked[0] != "demo" {
		t.Fatalf("source asked with %v, want [demo]", src.asked)
	}
	for _, want := range []string{
		"## Open requests for this role\n",
		"- req-1 operator_ask waiting needs_answer\n",
		"- req-2 approval open\n",
	} {
		if !strings.Contains(task, want) {
			t.Fatalf("handover lacks %q:\n%s", want, task)
		}
	}

	scheduled, _, err := handoverDeps(src).SpawnTask("demo", "claude-sonnet-5-5", "pass-x", "watch")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(scheduled, "- req-1 operator_ask waiting needs_answer\n") {
		t.Fatalf("scheduled task lacks the open request line:\n%s", scheduled)
	}
}

func TestSupervisorSpawnTaskOpenRequestsNoneAndCannotTell(t *testing.T) {
	none, _, err := handoverDeps(&handoverRequests{}).SpawnTask("demo", "claude-sonnet-5-5", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(none, "## Open requests for this role\nNone.\n") {
		t.Fatalf("empty source lacks the None line:\n%s", none)
	}

	failing := &handoverRequests{err: errors.New("sqlite: database is locked at /var/lib/store/secret.db")}
	unreadable, _, err := handoverDeps(failing).SpawnTask("demo", "claude-sonnet-5-5", "", "")
	if err != nil {
		t.Fatalf("a source error must not fail the spawn: %v", err)
	}
	if !strings.Contains(unreadable, "Open requests could not be read: cannot tell what is open.\n") {
		t.Fatalf("source error lacks the cannot-tell line:\n%s", unreadable)
	}
	if strings.Contains(unreadable, "database is locked") || strings.Contains(unreadable, "secret.db") {
		t.Fatalf("source error text reached the handover:\n%s", unreadable)
	}
}

func TestSupervisorSpawnTaskWithoutRequestSourceHasNoSection(t *testing.T) {
	task, _, err := handoverDeps(nil).SpawnTask("demo", "claude-sonnet-5-5", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(task, "Open requests for this role") {
		t.Fatalf("nil source still wrote the section:\n%s", task)
	}
}
