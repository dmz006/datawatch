package main

import (
	"testing"

	"github.com/dmz006/datawatch/internal/inference"
)

// Source: defect 526f0001 of feature 08-F038 (the ledger): GPU lanes follow the real engines.
func TestLaneEngineCountSumsTheNodeSlotsOfTheEntry(t *testing.T) {
	reg, _ := nodeTestRegistries(t,
		[]*inference.LLM{{Name: "pi-prompt", Kind: "pi-prompt", ComputeNodes: []string{"alpha", "beta"}}},
		map[string]int{"alpha": 0, "beta": 0})
	regFn := func() *inference.Registry { return reg }
	limits := map[string]int{"node:alpha": 1, "node:beta": 1}
	count := laneEngineCount(regFn, func(pool string) int { return limits[pool] })

	if n := count("pi-prompt"); n != 2 {
		t.Fatalf("two single-engine nodes = %d engines, want 2", n)
	}
	limits["node:beta"] = 0
	if n := count("pi-prompt"); n != 0 {
		t.Fatalf("an unlimited node = %d, want 0 (unknown)", n)
	}
	if n := count("claude-code"); n != 0 {
		t.Fatalf("an entry with no compute nodes = %d, want 0", n)
	}
	if n := laneEngineCount(nil, nil)("pi-prompt"); n != 0 {
		t.Fatalf("no registry = %d, want 0", n)
	}
}
