package delivery

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

const rulesBundleTail = "rules: a rule or who it is for cannot be told; no version is made"

func TestRulesBundleRefusalsNameOnlyIDsAndPositions(t *testing.T) {
	const words = "never push to main without the owner"
	good := rulesBundleInput("in-ok", RuleItem{ID: "id-ok", AllRoles: true, Text: "t"})
	items := func(it ...RuleItem) []RuleInput { return []RuleInput{good, rulesBundleInput("in-2", it...)} }
	fine := RuleItem{ID: "id-fine", AllRoles: true, Text: "t"}

	cases := []struct {
		name      string
		inputs    []RuleInput
		uncovered []string
		role      string
		want      string
	}{
		{"no role", []RuleInput{good}, nil, "", "rules: no role: "},
		{"bad input id", []RuleInput{good, rulesBundleInput(words, fine)}, nil, "r-a", "rules: input 1: id rejected: "},
		{"no reader", []RuleInput{good, {ID: "in-nil"}}, nil, "r-a", "rules: input in-nil: no reader: "},
		{"read failed", []RuleInput{good, rulesBundleFailingInput("in-bad", words)}, nil, "r-a", "rules: input in-bad: read failed: "},
		{"bad item id", items(fine, RuleItem{ID: words, AllRoles: true, Text: words}), nil, "r-a", "rules: input in-2: item 1: id rejected: "},
		{"bad item id for another project", items(fine, RuleItem{ID: words, Project: "p2", AllRoles: true, Text: "t"}), nil, "r-a", "rules: input in-2: item 1: id rejected: "},
		{"no audience", items(RuleItem{ID: "id-none", Text: words}), nil, "r-a", "rules: item id-none: no audience: "},
		{"empty role after a good one", items(RuleItem{ID: "id-er", Roles: []string{"r-a", ""}, Text: words}), nil, "r-a", "rules: item id-er: empty role: "},
		{"duplicate in one input", items(RuleItem{ID: "id-d", AllRoles: true, Text: words}, RuleItem{ID: "id-d", AllRoles: true, Text: "two"}), nil, "r-a", "rules: item id-d: duplicate: "},
		{"duplicate across inputs", items(RuleItem{ID: "id-ok", AllRoles: true, Text: words}), nil, "r-a", "rules: item id-ok: duplicate: "},
		{"bad uncovered id", []RuleInput{good}, []string{"u-1", words}, "r-a", "rules: uncovered 1: id rejected: "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, err := BuildRulesBundle(context.Background(), c.inputs, c.uncovered, c.role, "p1")
			if !errors.Is(err, ErrRuleItem) {
				t.Fatalf("error is not ErrRuleItem: %v", err)
			}
			if got := err.Error(); got != c.want+rulesBundleTail {
				t.Fatalf("error = %q, want %q", got, c.want+rulesBundleTail)
			}
			rulesBundleZero(t, b)
		})
	}
}

func TestRulesBundleReadErrorIsNotCarriedAlong(t *testing.T) {
	cause := errors.New("the rule words")
	in := RuleInput{ID: "in-1", Read: func(context.Context) ([]RuleItem, error) { return nil, cause }}
	_, err := BuildRulesBundle(context.Background(), []RuleInput{in}, nil, "r-a", "p1")
	if err == nil || errors.Is(err, cause) {
		t.Fatalf("the read error must not travel with the refusal: %v", err)
	}
}

func TestRulesBundleExactValuesAndCallerSlices(t *testing.T) {
	type key struct{}
	ctx := context.WithValue(context.Background(), key{}, "mine")
	roles := []string{"r-z", "r-a"}
	given := []RuleItem{
		{ID: "id-b", Project: "p1", Roles: roles, Text: "bé\t"},
		{ID: "id-a", AllRoles: true, Text: "  alpha \n\n"},
		{ID: "id-skip-role", Roles: []string{"r-z"}, Text: "no"},
		{ID: "id-a", Project: "p2", AllRoles: true, Text: "another project's"},
		{ID: "id-b", Roles: []string{"r-z"}, Text: "another role's"},
	}
	var sawCtx any
	in := RuleInput{ID: "in-1", Read: func(c context.Context) ([]RuleItem, error) {
		sawCtx = c.Value(key{})
		return given, nil
	}}
	uncovered := []string{"u-b", "u-a", "u-b"}

	got, err := BuildRulesBundle(ctx, []RuleInput{in}, uncovered, "r-a", "p1")
	if err != nil {
		t.Fatal(err)
	}
	want := RulesBundle{
		Version:       "rv1.f57e5e6df25605fc77258c9cbe162df4e244ec7e2ac26fbb85e8654929828c0d",
		Text:          "[id-a]\n  alpha \n\n\n[id-b]\nbé\t\n",
		ItemIDs:       []string{"id-a", "id-b"},
		Uncovered:     []string{"u-a", "u-b"},
		Chars:         29,
		CharsBySource: map[string]int{"in-1": 29},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bundle = %#v, want %#v", got, want)
	}
	if sawCtx != "mine" {
		t.Fatalf("Read did not get the caller's context: %v", sawCtx)
	}
	if !reflect.DeepEqual(uncovered, []string{"u-b", "u-a", "u-b"}) {
		t.Fatalf("caller's uncovered slice changed: %v", uncovered)
	}
	if given[0].ID != "id-b" || given[1].ID != "id-a" || !reflect.DeepEqual(roles, []string{"r-z", "r-a"}) {
		t.Fatalf("caller's items changed: %v %v", given, roles)
	}
}

func TestRulesBundleOfNothingAndOfAllProjectsOnly(t *testing.T) {
	got, err := BuildRulesBundle(context.Background(), []RuleInput{
		rulesBundleInput("in-1", RuleItem{ID: "id-p", Project: "p1", AllRoles: true, Text: "t"}),
	}, nil, "r-a", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "rv1.e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" ||
		got.Text != "" || len(got.ItemIDs) != 0 || len(got.Uncovered) != 0 {
		t.Fatalf("bundle of nothing = %#v", got)
	}
}
