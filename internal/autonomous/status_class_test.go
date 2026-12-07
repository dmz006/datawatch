package autonomous

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous/statusmodel"
)

func declaredPRDStatuses(t *testing.T) []PRDStatus {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source files (%v)", err)
	}
	var out []PRDStatus
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, spec := range g.Specs {
				v := spec.(*ast.ValueSpec)
				if id, ok := v.Type.(*ast.Ident); !ok || id.Name != "PRDStatus" {
					continue
				}
				for _, expr := range v.Values {
					lit, ok := expr.(*ast.BasicLit)
					if !ok {
						t.Fatalf("%s: %s has a value this test cannot read", path, v.Names[0].Name)
					}
					s, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatal(err)
					}
					out = append(out, PRDStatus(s))
				}
			}
		}
	}
	if !slices.Contains(out, PRDDraft) {
		t.Fatalf("the source read found %v", out)
	}
	return out
}

func automatonRow(s PRDStatus) (statusmodel.Entry, bool) {
	for _, e := range statusmodel.Table() {
		if e.Level == statusmodel.LevelAutomaton && e.Engine == string(s) && e.Cause == (statusmodel.Cause{}) {
			return e, true
		}
	}
	return statusmodel.Entry{}, false
}

// Source: status design section 2 (every stored status has a class); "ended" is the status table's ended kind.
func TestEveryPRDStatusHasAClass(t *testing.T) {
	declared := declaredPRDStatuses(t)
	for _, s := range declared {
		class, ok := prdStatusClasses[s]
		if !ok {
			t.Errorf("%q has no class", s)
			continue
		}
		if got := ClassOfPRDStatus(s); got != class {
			t.Errorf("ClassOfPRDStatus(%q) = %q, want %q", s, got, class)
		}
		row, ok := automatonRow(s)
		if !ok {
			t.Errorf("%q has no row in the status table", s)
			continue
		}
		want := StatusClassOpen
		switch {
		case row.Kind == statusmodel.KindEnded:
			want = StatusClassEnded
		case s == PRDBuiltAwaitingProof:
			want = StatusClassBuilt
		}
		if class != want {
			t.Errorf("%q is %q, want %q", s, class, want)
		}
	}
	if len(prdStatusClasses) != len(declared) {
		t.Errorf("%d classed values for %d declared statuses", len(prdStatusClasses), len(declared))
	}
	if got := ClassOfPRDStatus("not_a_status"); got != StatusClassOpen {
		t.Errorf("an unknown status is %q: it must never read as built or ended", got)
	}
}

// Source: status design section 2 ("Built, awaiting proof" is a stored value of the Automaton).
func TestBuiltAwaitingProofHasItsOwnCode(t *testing.T) {
	row, ok := automatonRow(PRDBuiltAwaitingProof)
	if !ok {
		t.Fatalf("no Automaton row for the stored value %q", PRDBuiltAwaitingProof)
	}
	if row.Code != "built_awaiting_proof" || row.Kind != statusmodel.KindWaiting || row.Text != "Built, awaiting proof" {
		t.Fatalf("row = %s %s %q", row.Kind, row.Code, row.Text)
	}
}
