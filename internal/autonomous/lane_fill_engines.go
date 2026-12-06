package autonomous

// LaneEngineCountFn reports how many engines a backend's LLM entry really has
// (the slots of its compute nodes); 0 means unknown, and then no cap applies.
type LaneEngineCountFn func(backend string) int

// SetLaneEngineCount wires the real engine count the GPU lane count is capped
// by. Without it the pool cap alone decides.
func (m *Manager) SetLaneEngineCount(fn LaneEngineCountFn) {
	if m == nil {
		return
	}
	if fn == nil {
		m.laneEngines.Store(nil)
		return
	}
	m.laneEngines.Store(&fn)
}

// laneFillApplyEngineCount lowers the GPU lane count to the real engines when
// they are fewer than the pool cap allows. It never raises a count.
func (c *Coordinator) laneFillApplyEngineCount(cfg LaneFillConfig, counts LaneFillLaneCounts) (LaneFillConfig, LaneFillLaneCounts) {
	if c == nil || c.m == nil {
		return cfg, counts
	}
	fn := c.m.laneEngines.Load()
	if fn == nil || *fn == nil || !cfg.EffectiveLaneCountsFromCaps() {
		return cfg, counts
	}
	if n := (*fn)(cfg.EffectiveGPUBackend()); n > 0 && n < counts.GPU.Effective {
		counts.GPU.Effective = n
		counts.GPU.Reason = "capped by the real engines of the entry's compute nodes"
		cfg.GPULanes = n
	}
	return cfg, counts
}
