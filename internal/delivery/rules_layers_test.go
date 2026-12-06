package delivery

import (
	"context"
	"reflect"
	"testing"
)

func layerItem(id, text string) RuleItem {
	return RuleItem{ID: id, AllRoles: true, Text: text}
}

func TestHigherLayerWinsByRuleId(t *testing.T) {
	// Design piece 5: layers are merged by rule id, higher wins.
	published := RuleLayer{Name: "published", Items: []RuleItem{layerItem("rule-b", "b published"), layerItem("rule-a", "a published")}}
	local := RuleLayer{Name: "local", Items: []RuleItem{layerItem("rule-a", "a local")}}

	merged, clashes := MergeRuleLayers(published, local)

	want := []RuleItem{layerItem("rule-a", "a local"), layerItem("rule-b", "b published")}
	if !reflect.DeepEqual(merged, want) {
		t.Fatalf("merged = %+v, want %+v", merged, want)
	}
	wantClash := []LayerClash{{RuleID: "rule-a", Lower: "published", Higher: "local", Why: "replaced"}}
	if !reflect.DeepEqual(clashes, wantClash) {
		t.Fatalf("clashes = %+v, want %+v", clashes, wantClash)
	}
}

func TestPackUpdateKeepsLocalChangeAndReportsClash(t *testing.T) {
	// Design piece 5: a pack update keeps local changes and reports clashes.
	updated := RuleLayer{Name: "published", Items: []RuleItem{layerItem("rule-a", "a published v2"), layerItem("rule-b", "same")}}
	local := RuleLayer{Name: "local", Items: []RuleItem{layerItem("rule-a", "a local"), layerItem("rule-b", "same")}}

	merged, clashes := MergeRuleLayers(updated, local)

	if merged[0].Text != "a local" {
		t.Fatalf("local text lost: %q", merged[0].Text)
	}
	if len(clashes) != 1 || clashes[0].RuleID != "rule-a" {
		t.Fatalf("want one clash for rule-a, got %+v", clashes)
	}
}

func TestRuleOnlyInAHigherLayerIsAdded(t *testing.T) {
	// Design piece 5: layers are merged by rule id, higher wins.
	published := RuleLayer{Name: "published", Items: []RuleItem{layerItem("rule-a", "a")}}
	community := RuleLayer{Name: "community", Items: []RuleItem{layerItem("rule-c", "c")}}
	local := RuleLayer{Name: "local", Items: []RuleItem{layerItem("rule-b", "b")}}

	merged, clashes := MergeRuleLayers(published, community, local)

	var ids []string
	for _, it := range merged {
		ids = append(ids, it.ID)
	}
	if !reflect.DeepEqual(ids, []string{"rule-a", "rule-b", "rule-c"}) {
		t.Fatalf("ids = %v", ids)
	}
	if len(clashes) != 0 {
		t.Fatalf("an added rule is no clash, got %+v", clashes)
	}
}

func TestMergeDoesNotChangeItsInputs(t *testing.T) {
	// Design piece 5: layers are merged by rule id, higher wins.
	low := RuleLayer{Name: "published", Items: []RuleItem{{ID: "rule-a", Roles: []string{"r-a"}, Text: "low"}, layerItem("rule-b", "b")}}
	high := RuleLayer{Name: "local", Items: []RuleItem{{ID: "rule-a", Roles: []string{"r-b"}, Text: "high"}}}
	lowBefore := RuleLayer{Name: low.Name, Items: append([]RuleItem(nil), low.Items...)}
	lowBefore.Items[0].Roles = append([]string(nil), low.Items[0].Roles...)

	merged, _ := MergeRuleLayers(low, high)
	merged[0].Roles[0] = "changed"
	merged[1].Text = "changed"

	if !reflect.DeepEqual(low, lowBefore) {
		t.Fatalf("lowest layer changed: %+v, was %+v", low, lowBefore)
	}
	if high.Items[0].Roles[0] != "r-b" || high.Items[0].Text != "high" {
		t.Fatalf("higher layer changed: %+v", high)
	}
}

func TestLayeredInputGivesTheSameBundleVersionAsTheMergedItems(t *testing.T) {
	// Design piece 5: layers are merged by rule id, higher wins.
	published := RuleLayer{Name: "published", Items: []RuleItem{layerItem("rule-a", "a published"), layerItem("rule-b", "b")}}
	local := RuleLayer{Name: "local", Items: []RuleItem{layerItem("rule-a", "a local")}}
	ctx := context.Background()

	merged, _ := MergeRuleLayers(published, local)
	direct, err := BuildRulesBundle(ctx, []RuleInput{rulesBundleInput("in-1", merged...)}, nil, "r-a", "")
	if err != nil {
		t.Fatal(err)
	}
	layered, err := BuildRulesBundle(ctx, []RuleInput{LayeredInput("in-1", published, local)}, nil, "r-a", "")
	if err != nil {
		t.Fatal(err)
	}

	if layered.Version != direct.Version {
		t.Fatalf("version %q, want %q", layered.Version, direct.Version)
	}
}

func TestHigherLayerKeepsItemsWithNoIdAtTheEndAndReportsThem(t *testing.T) {
	// Design piece 5: layers are merged by rule id, higher wins.
	published := RuleLayer{Name: "published", Items: []RuleItem{layerItem("", "free one"), layerItem("rule-a", "a")}}
	local := RuleLayer{Name: "local", Items: []RuleItem{layerItem("", "free two")}}

	merged, clashes := MergeRuleLayers(published, local)

	if len(merged) != 3 || merged[0].ID != "rule-a" || merged[1].Text != "free one" || merged[2].Text != "free two" {
		t.Fatalf("merged = %+v", merged)
	}
	if len(clashes) != 2 || clashes[0].Why != "no id" || clashes[1].Why != "no id" {
		t.Fatalf("clashes = %+v", clashes)
	}
}
