package supervisorloop

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

type openReqFake struct {
	lines []OpenRequestLine
	err   error
}

func (f openReqFake) OpenRequests(project string) ([]OpenRequestLine, error) { return f.lines, f.err }

// Source: docs/howto/requests.md, "Who gets it", and docs/howto/supervisor-fresh-sessions.md, "The three layers" (open requests in the handover).
func TestHandoverListsOpenAsks(t *testing.T) {
	a := newAssembler()
	a.Requests = openReqFake{lines: []OpenRequestLine{
		{ID: "ask-1", Kind: "reply", State: "open", Reason: "awaiting-gate"},
		{ID: "ask-2", Kind: "reply", State: "open"},
	}}
	h, err := a.AssembleHandover("alpha")
	if err != nil {
		t.Fatal(err)
	}
	out := h.Render()
	rules := strings.Index(out, "## Rules")
	if rules < 0 {
		t.Fatal("rendered handover has no Rules section")
	}
	if strings.Count(out[:rules], "\n- ask-") != 2 {
		t.Fatalf("want two request lines before the Rules section, got:\n%s", out)
	}
	for _, want := range []string{
		"## Open requests for this role",
		"\n- ask-1 reply open awaiting-gate",
		"\n- ask-2 reply open",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}

	var many []OpenRequestLine
	for i := 1; i <= 45; i++ {
		many = append(many, OpenRequestLine{ID: fmt.Sprintf("rq-%d", i), Kind: "reply", State: "open"})
	}
	a2 := newAssembler()
	a2.Requests = openReqFake{lines: many}
	h2, err := a2.AssembleHandover("alpha")
	if err != nil {
		t.Fatal(err)
	}
	out2 := h2.Render()
	if strings.Count(out2, "\n- rq-") != 40 {
		t.Fatalf("want 40 listed lines\n%s", out2)
	}
	if !strings.Contains(out2, "- and 5 more: list the requests for the rest") {
		t.Fatal("missing the 'and 5 more' line")
	}

	a3 := newAssembler()
	a3.Requests = openReqFake{err: errors.New("vault down")}
	h3, err := a3.AssembleHandover("alpha")
	if err != nil {
		t.Fatalf("a source error must not fail the handover: %v", err)
	}
	out3 := h3.Render()
	if !strings.Contains(out3, "Open requests could not be read: cannot tell what is open.") {
		t.Fatalf("missing the cannot-tell line\n%s", out3)
	}
	if strings.Contains(out3, "vault down") {
		t.Fatal("the source error text leaked into the handover")
	}

	h4, err := newAssembler().AssembleHandover("alpha")
	if err != nil {
		t.Fatal(err)
	}
	out4 := h4.Render()
	if strings.Contains(out4, "## Open requests for this role") {
		t.Fatal("the heading must be absent without a source")
	}

	for name, s := range map[string]string{"two": out, "many": out2, "error": out3, "nil": out4} {
		if !strings.HasSuffix(s, endingSection) {
			t.Fatalf("%s handover does not end with the ending section", name)
		}
	}
}
