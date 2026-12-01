package delivery

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func rulesBundleInput(id string, items ...RuleItem) RuleInput {
	return RuleInput{ID: id, Read: func(context.Context) ([]RuleItem, error) {
		return items, nil
	}}
}

func rulesBundleFailingInput(id, message string) RuleInput {
	return RuleInput{ID: id, Read: func(context.Context) ([]RuleItem, error) {
		return nil, errors.New(message)
	}}
}

func rulesBundleZero(t *testing.T, b RulesBundle) {
	t.Helper()
	if b.Version != "" || b.Text != "" || b.ItemIDs != nil || b.Uncovered != nil {
		t.Fatalf("expected zero bundle, got %+v", b)
	}
}

func TestRulesBundleKeepsEveryApplyingRuleWholeAndVersionsIt(t *testing.T) {
	ctx := context.Background()

	t.Run("picks items by role and project", func(t *testing.T) {
		items := []RuleItem{
			{ID: "id-all", AllRoles: true, Text: "text all"},
			{ID: "id-p2-a", Project: "p2", Roles: []string{"r-a"}, Text: "text p2"},
			{ID: "id-p1-a", Project: "p1", Roles: []string{"r-a"}, Text: "text p1"},
			{ID: "id-p1-b", Project: "p1", Roles: []string{"r-b"}, Text: "text p1-b"},
		}
		in := rulesBundleInput("in-1", items...)

		b, err := BuildRulesBundle(ctx, []RuleInput{in}, nil, "r-a", "p1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if b.Text != "[id-all]\ntext all\n[id-p1-a]\ntext p1\n" {
			t.Fatalf("unexpected text: %q", b.Text)
		}
		if len(b.ItemIDs) != 2 || b.ItemIDs[0] != "id-all" || b.ItemIDs[1] != "id-p1-a" {
			t.Fatalf("unexpected ids: %v", b.ItemIDs)
		}

		b2, err := BuildRulesBundle(ctx, []RuleInput{in}, nil, "r-a", "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if b2.Text != "[id-all]\ntext all\n" {
			t.Fatalf("unexpected text: %q", b2.Text)
		}
		if len(b2.ItemIDs) != 1 || b2.ItemIDs[0] != "id-all" {
			t.Fatalf("unexpected ids: %v", b2.ItemIDs)
		}
	})

	t.Run("keeps a 200000 byte text whole", func(t *testing.T) {
		big := strings.Repeat("ab", 100000)
		in := rulesBundleInput("in-1", RuleItem{ID: "id-big", AllRoles: true, Text: big})
		b, err := BuildRulesBundle(ctx, []RuleInput{in}, nil, "r-a", "p1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if b.Text != "[id-big]\n"+big+"\n" {
			t.Fatalf("text not kept whole: got %d bytes, want %d", len(b.Text), len("[id-big]")+1+len(big)+1)
		}
	})

	t.Run("same items in another input order", func(t *testing.T) {
		a := rulesBundleInput("in-a", RuleItem{ID: "id-a", AllRoles: true, Text: "ta"})
		b := rulesBundleInput("in-b", RuleItem{ID: "id-b", AllRoles: true, Text: "tb"})
		first, err := BuildRulesBundle(ctx, []RuleInput{a, b}, nil, "r-a", "p1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		second, err := BuildRulesBundle(ctx, []RuleInput{b, a}, nil, "r-a", "p1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if first.Version != second.Version {
			t.Fatalf("version depends on input order: %s vs %s", first.Version, second.Version)
		}
		if first.Text != second.Text {
			t.Fatalf("text depends on input order: %q vs %q", first.Text, second.Text)
		}
	})

	t.Run("version follows applying text only", func(t *testing.T) {
		other := rulesBundleInput("in-other", RuleItem{ID: "id-other", Project: "p2", AllRoles: true, Text: "x"})
		otherChanged := rulesBundleInput("in-other", RuleItem{ID: "id-other", Project: "p2", AllRoles: true, Text: "changed"})
		alpha := rulesBundleInput("in-1", RuleItem{ID: "id-1", AllRoles: true, Text: "alpha"})
		beta := rulesBundleInput("in-1", RuleItem{ID: "id-1", AllRoles: true, Text: "beta"})

		va, err := BuildRulesBundle(ctx, []RuleInput{alpha, other}, nil, "r-a", "p1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		vb, err := BuildRulesBundle(ctx, []RuleInput{beta, other}, nil, "r-a", "p1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if va.Version == vb.Version {
			t.Fatal("changing an applying text did not change the version")
		}
		va2, err := BuildRulesBundle(ctx, []RuleInput{alpha, other}, nil, "r-a", "p1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if va2.Version != va.Version {
			t.Fatalf("a, b, a did not return to the first version: %s %s %s", va.Version, vb.Version, va2.Version)
		}
		vn, err := BuildRulesBundle(ctx, []RuleInput{alpha, otherChanged}, nil, "r-a", "p1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if vn.Version != va.Version {
			t.Fatal("changing a non-applying text changed the version")
		}
	})

	t.Run("version shape", func(t *testing.T) {
		in := rulesBundleInput("in-1", RuleItem{ID: "id-1", AllRoles: true, Text: "t"})
		b, err := BuildRulesBundle(ctx, []RuleInput{in}, nil, "r-a", "p1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !versionRe.MatchString(b.Version) {
			t.Fatalf("version does not match versionRe: %s", b.Version)
		}
		if strings.Contains(b.Version, ":") {
			t.Fatalf("version contains a colon: %s", b.Version)
		}
		if err := CheckScopeID(b.Version); err != nil {
			t.Fatalf("version does not pass CheckScopeID: %v", err)
		}
	})

	t.Run("read error stays out of the message", func(t *testing.T) {
		in := rulesBundleFailingInput("in-sec", "SECRETWORDS")
		b, err := BuildRulesBundle(ctx, []RuleInput{in}, nil, "r-a", "p1")
		if err == nil {
			t.Fatal("expected an error")
		}
		if !errors.Is(err, ErrRuleItem) {
			t.Fatalf("error is not ErrRuleItem: %v", err)
		}
		if !strings.Contains(err.Error(), "in-sec") {
			t.Fatalf("error does not name the input id: %v", err)
		}
		if strings.Contains(err.Error(), "SECRETWORDS") {
			t.Fatalf("error leaks the read error text: %v", err)
		}
		rulesBundleZero(t, b)
	})

	t.Run("refusals", func(t *testing.T) {
		cases := []struct {
			name   string
			inputs []RuleInput
			role   string
		}{
			{
				"item with no audience for another project",
				[]RuleInput{rulesBundleInput("in-1", RuleItem{ID: "id-none", Project: "p2", Text: "t"})},
				"r-a",
			},
			{
				"item with an empty role",
				[]RuleInput{rulesBundleInput("in-1", RuleItem{ID: "id-er", AllRoles: true, Roles: []string{""}, Text: "t"})},
				"r-a",
			},
			{
				"two applying items with one id",
				[]RuleInput{
					rulesBundleInput("in-1", RuleItem{ID: "id-dupe", AllRoles: true, Text: "one"}),
					rulesBundleInput("in-2", RuleItem{ID: "id-dupe", AllRoles: true, Text: "two"}),
				},
				"r-a",
			},
			{
				"empty role",
				[]RuleInput{rulesBundleInput("in-1", RuleItem{ID: "id-1", AllRoles: true, Text: "t"})},
				"",
			},
		}
		for _, c := range cases {
			b, err := BuildRulesBundle(ctx, c.inputs, nil, c.role, "p1")
			if err == nil {
				t.Fatalf("%s: expected an error", c.name)
			}
			if !errors.Is(err, ErrRuleItem) {
				t.Fatalf("%s: error is not ErrRuleItem: %v", c.name, err)
			}
			rulesBundleZero(t, b)
		}
	})

	t.Run("uncovered sorted once without touching the version", func(t *testing.T) {
		in := rulesBundleInput("in-1", RuleItem{ID: "id-1", AllRoles: true, Text: "t"})
		plain, err := BuildRulesBundle(ctx, []RuleInput{in}, nil, "r-a", "p1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		b, err := BuildRulesBundle(ctx, []RuleInput{in}, []string{"b", "a", "a"}, "r-a", "p1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(b.Uncovered) != 2 || b.Uncovered[0] != "a" || b.Uncovered[1] != "b" {
			t.Fatalf("unexpected uncovered: %v", b.Uncovered)
		}
		if b.Version != plain.Version {
			t.Fatalf("uncovered changed the version: %s vs %s", b.Version, plain.Version)
		}
	})

	t.Run("no items is not an error", func(t *testing.T) {
		b, err := BuildRulesBundle(ctx, []RuleInput{}, nil, "r-a", "p1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if b.Text != "" {
			t.Fatalf("expected empty text, got %q", b.Text)
		}
		if b.Version == "" {
			t.Fatal("expected a version of nothing, got empty")
		}
	})
}
