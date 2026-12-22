package delivery

import (
	"context"
	"maps"
	"slices"
)

type RuleLayer struct {
	Name  string
	Items []RuleItem
}

type LayerClash struct {
	RuleID string
	Lower  string
	Higher string
	Why    string
}

func copyRuleItem(it RuleItem) RuleItem {
	if it.Roles != nil {
		it.Roles = append([]string(nil), it.Roles...)
	}
	return it
}

func MergeRuleLayers(layers ...RuleLayer) (merged []RuleItem, clashes []LayerClash) {
	byID := map[string][]RuleItem{}
	owner := map[string]string{}
	var noID []RuleItem

	for _, layer := range layers {
		mine := map[string][]RuleItem{}
		for _, it := range layer.Items {
			if it.ID == "" {
				noID = append(noID, copyRuleItem(it))
				clashes = append(clashes, LayerClash{Higher: layer.Name, Why: "no id"})
				continue
			}
			mine[it.ID] = append(mine[it.ID], copyRuleItem(it))
		}
		for _, id := range slices.Sorted(maps.Keys(mine)) {
			for _, old := range byID[id] {
				if !slices.ContainsFunc(mine[id], func(it RuleItem) bool { return it.Text == old.Text }) {
					clashes = append(clashes, LayerClash{RuleID: id, Lower: owner[id], Higher: layer.Name, Why: "replaced"})
				}
			}
			byID[id] = mine[id]
			owner[id] = layer.Name
		}
	}

	for _, id := range slices.Sorted(maps.Keys(byID)) {
		merged = append(merged, byID[id]...)
	}
	return append(merged, noID...), clashes
}

func LayeredInput(id string, layers ...RuleLayer) RuleInput {
	return RuleInput{ID: id, Read: func(context.Context) ([]RuleItem, error) {
		merged, _ := MergeRuleLayers(layers...)
		return merged, nil
	}}
}
