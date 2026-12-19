package inference

import "testing"

// Source: docs/howto/llm-registry.md, Back-compat: single Model field: removing a model clears `model` only when it names the removed model and no remaining `models` entry uses it.
func TestRemoveModelPairKeepsSingleWhenNothingWasRemoved(t *testing.T) {
	body := map[string]any{"model": "x", "models": []any{map[string]any{"model": "y", "node": "n"}}}
	RemoveModelPair(body, "x", "")
	if body["model"] != "x" {
		t.Errorf("single model = %v after a removal that matched nothing, want x", body["model"])
	}
}

// Source: docs/howto/llm-registry.md, EnabledModel per-node model pairs: a removal with a node leaves the same model on other nodes.
func TestRemoveModelPairKeepsTheSameModelOnAnotherNode(t *testing.T) {
	body := map[string]any{"models": []any{
		map[string]any{"model": "x", "node": "a"},
		map[string]any{"model": "x", "node": "b"},
	}}
	RemoveModelPair(body, "x", "a")
	kept, _ := body["models"].([]any)
	if len(kept) != 1 || kept[0].(map[string]any)["node"] != "b" {
		t.Errorf("models = %v, want only the pair on node b", kept)
	}
}

// Source: docs/howto/llm-registry.md, EnabledModel per-node model pairs: an entry that is not a pair is kept as it is.
func TestRemoveModelPairKeepsEntriesThatAreNotPairs(t *testing.T) {
	body := map[string]any{"models": []any{"plain", map[string]any{"model": "x"}}}
	RemoveModelPair(body, "x", "")
	kept, _ := body["models"].([]any)
	if len(kept) != 1 || kept[0] != "plain" {
		t.Errorf("models = %v, want only the plain entry", kept)
	}
}
