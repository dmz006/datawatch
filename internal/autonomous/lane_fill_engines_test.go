package autonomous

import "testing"

func gpuLaneCount(cfg LaneFillConfig) int {
	n := 0
	for _, l := range BuildLanes(cfg, nil, LaneEvidence{}).Lanes {
		if l.Type == LaneTypeGPU {
			n++
		}
	}
	return n
}

// Lane counts and occupancy are true (design piece 57): GPU lanes follow the real engines.
func TestGPULaneCountIsTheSmallerOfPoolCapAndRealEngines(t *testing.T) {
	src := &laneFillCapsFake{}
	src.set(LaneCapEntry{Backend: "pi-prompt", Enabled: true, Cap: 3})
	m := &Manager{}
	m.SetLaneEngineCount(func(backend string) int {
		if backend == "pi-prompt" {
			return 2
		}
		return 0
	})
	c := &Coordinator{m: m}

	cfg, counts := laneFillDeriveCounts(capsConfig(), src)
	cfg, counts = c.laneFillApplyEngineCount(cfg, counts)
	if counts.GPU.Effective != 2 || cfg.EffectiveGPULanes() != 2 {
		t.Fatalf("gpu count = %+v (cfg %d), want 2", counts.GPU, cfg.EffectiveGPULanes())
	}
	if n := gpuLaneCount(cfg); n != 2 {
		t.Fatalf("gpu lanes = %d, want 2 (a third lane would raise a false idle alarm)", n)
	}
}

// Lane counts and occupancy are true (design piece 57): the engine figure only lowers a count.
func TestGPULaneCountEngineFigureNeverRaisesOrGuesses(t *testing.T) {
	src := &laneFillCapsFake{}
	src.set(LaneCapEntry{Backend: "pi-prompt", Enabled: true, Cap: 3})
	for name, engines := range map[string]int{"more engines than cap": 5, "engines unknown": 0} {
		m := &Manager{}
		m.SetLaneEngineCount(func(string) int { return engines })
		cfg, counts := (&Coordinator{m: m}).laneFillApplyEngineCount(laneFillDeriveCounts(capsConfig(), src))
		if counts.GPU.Effective != 3 || cfg.EffectiveGPULanes() != 3 {
			t.Errorf("%s: gpu count = %+v, want 3 from the cap", name, counts.GPU)
		}
	}
}
