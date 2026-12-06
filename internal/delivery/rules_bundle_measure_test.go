package delivery

import (
	"context"
	"testing"
)

// Design piece 9: measure characters of rules per role and source.
func TestRulesBundleCountsCharactersPerSource(t *testing.T) {
	ctx := context.Background()
	core := rulesBundleInput("in-core",
		RuleItem{ID: "id-a", AllRoles: true, Text: "bé"},
		RuleItem{ID: "id-b", Roles: []string{"r-a"}, Text: "xyz"},
		RuleItem{ID: "id-other-role", Roles: []string{"r-z"}, Text: "not counted"},
	)
	pack := rulesBundleInput("in-pack",
		RuleItem{ID: "id-c", Project: "p1", AllRoles: true, Text: "12345"},
		RuleItem{ID: "id-other-project", Project: "p2", AllRoles: true, Text: "not counted"},
	)
	empty := rulesBundleInput("in-empty")

	b, err := BuildRulesBundle(ctx, []RuleInput{core, pack, empty}, nil, "r-a", "p1")
	if err != nil {
		t.Fatal(err)
	}
	// Each item counts as written: "[id]\n" + text + "\n", in runes.
	want := map[string]int{"in-core": len("[id-a]\n") + 2 + 1 + len("[id-b]\n") + 3 + 1, "in-pack": len("[id-c]\n") + 5 + 1}
	if len(b.CharsBySource) != len(want) {
		t.Fatalf("sources = %v, want %v", b.CharsBySource, want)
	}
	total := 0
	for k, v := range want {
		if b.CharsBySource[k] != v {
			t.Fatalf("source %s = %d, want %d", k, b.CharsBySource[k], v)
		}
		total += v
	}
	if b.Chars != total {
		t.Fatalf("Chars = %d, want %d", b.Chars, total)
	}
	if got := len([]rune(b.Text)); got != b.Chars {
		t.Fatalf("Chars = %d but Text holds %d runes", b.Chars, got)
	}
}

// Design piece 9: measure characters of rules per role and source.
func TestRulesBundleVersionIsUnchangedByTheMeasure(t *testing.T) {
	given := []RuleItem{
		{ID: "id-b", Project: "p1", Roles: []string{"r-z", "r-a"}, Text: "bé\t"},
		{ID: "id-a", AllRoles: true, Text: "  alpha \n\n"},
		{ID: "id-skip-role", Roles: []string{"r-z"}, Text: "no"},
		{ID: "id-a", Project: "p2", AllRoles: true, Text: "another project's"},
		{ID: "id-b", Roles: []string{"r-z"}, Text: "another role's"},
	}
	got, err := BuildRulesBundle(context.Background(), []RuleInput{rulesBundleInput("in-1", given...)}, []string{"u-b", "u-a", "u-b"}, "r-a", "p1")
	if err != nil {
		t.Fatal(err)
	}
	if want := "rv1.f57e5e6df25605fc77258c9cbe162df4e244ec7e2ac26fbb85e8654929828c0d"; got.Version != want {
		t.Fatalf("version = %s, want %s", got.Version, want)
	}
	if got.Text != "[id-a]\n  alpha \n\n\n[id-b]\nbé\t\n" || len(got.ItemIDs) != 2 {
		t.Fatalf("text or ids changed: %q %v", got.Text, got.ItemIDs)
	}
}
