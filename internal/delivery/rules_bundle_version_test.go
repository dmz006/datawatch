package delivery

import (
	"context"
	"testing"
)

func TestRulesBundleVersionChangesWhenTextKeepsItsLength(t *testing.T) {
	version := func(text string) string {
		inputs := []RuleInput{{ID: "in-1", Read: func(context.Context) ([]RuleItem, error) {
			return []RuleItem{{ID: "rule-1", AllRoles: true, Text: text}}, nil
		}}}
		bundle, err := BuildRulesBundle(context.Background(), inputs, nil, "r-a", "p1")
		if err != nil {
			t.Fatal(err)
		}
		return bundle.Version
	}
	if version("push is allowed") == version("push is refused") {
		t.Fatal("two different rule texts of the same length got the same version")
	}
}
