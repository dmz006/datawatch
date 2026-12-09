package delivery

import (
	"context"
	"sort"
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
	byID := map[string]RuleItem{}
	owner := map[string]string{}
	var noID []RuleItem

	for _, layer := range layers {
		for _, it := range layer.Items {
			if it.ID == "" {
				noID = append(noID, copyRuleItem(it))
				clashes = append(clashes, LayerClash{Higher: layer.Name, Why: "no id"})
				continue
			}
			if old, ok := byID[it.ID]; ok && old.Text != it.Text {
				clashes = append(clashes, LayerClash{RuleID: it.ID, Lower: owner[it.ID], Higher: layer.Name, Why: "replaced"})
			}
			byID[it.ID] = copyRuleItem(it)
			owner[it.ID] = layer.Name
		}
	}

	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		merged = append(merged, byID[id])
	}
	return append(merged, noID...), clashes
}

func LayeredInput(id string, layers ...RuleLayer) RuleInput {
	return RuleInput{ID: id, Read: func(context.Context) ([]RuleItem, error) {
		merged, _ := MergeRuleLayers(layers...)
		return merged, nil
	}}
}
