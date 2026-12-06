package autonomous

import (
	"sort"
	"strings"

	"github.com/dmz006/datawatch/internal/capacity"
)

// SupervisorWatchClaudeOverSubject is the fixed subject: there is one Claude pool.
const SupervisorWatchClaudeOverSubject = "claude-code"

// supervisorWatchHostPool is the pool pool_over never flags.
const supervisorWatchHostPool = "host"

// DefaultSupervisorWatchClaudeLimitFallback is the detector's limit for an absent or 0-limit Claude pool.
const DefaultSupervisorWatchClaudeLimitFallback = 1

// supervisorWatchLedgerPools pairs each checked pool with the family whose workers must hold its leases.
var supervisorWatchLedgerPools = []struct{ pool, family string }{
	{"llm:pi-prompt", "pi-prompt"},
	{supervisorWatchClaudePool, supervisorWatchClaudeFamily},
}

const (
	supervisorWatchClaudePool   = "llm:claude-code"
	supervisorWatchClaudeFamily = "claude-code"
)

// SupervisorWatchCapacitySource is what the checks read: ledger pools and live worker families.
type SupervisorWatchCapacitySource interface {
	CapacityPools() []capacity.PoolStatus
	LiveWorkerFamilies() []string
}

// SupervisorWatchCapacity runs the capacity checks. A nil source finds nothing.
type SupervisorWatchCapacity struct {
	Source SupervisorWatchCapacitySource
}

// NewSupervisorWatchCapacity wires the capacity checks over src.
func NewSupervisorWatchCapacity(src SupervisorWatchCapacitySource) *SupervisorWatchCapacity {
	return &SupervisorWatchCapacity{Source: src}
}

func (c *SupervisorWatchCapacity) pools() []capacity.PoolStatus {
	if c == nil || c.Source == nil {
		return nil
	}
	return c.Source.CapacityPools()
}

// CheckPoolOver flags each limited non-host pool holding more than its limit; limit 0 is unlimited, as the ledger reads it.
func (c *SupervisorWatchCapacity) CheckPoolOver() []SupervisorWatchFinding {
	var out []SupervisorWatchFinding
	for _, p := range c.pools() {
		if p.Name == supervisorWatchHostPool || p.Limit <= 0 || p.Held <= p.Limit {
			continue
		}
		out = append(out, SupervisorWatchFinding{
			Kind: SupervisorWatchPoolOver, Subject: p.Name,
			Text: SupervisorWatchPoolOverText(p.Name, p.Held, p.Limit, p.Holders),
		})
	}
	return out
}

// CheckClaudeOver flags more live Claude workers than the pool limit, where a missing pool or limit 0 counts as the fallback.
func (c *SupervisorWatchCapacity) CheckClaudeOver() []SupervisorWatchFinding {
	if c == nil || c.Source == nil {
		return nil
	}
	live := supervisorWatchCountFamily(c.Source.LiveWorkerFamilies(), supervisorWatchClaudeFamily)
	limit := 0
	for _, p := range c.pools() {
		if p.Name == supervisorWatchClaudePool {
			limit = p.Limit
		}
	}
	effective := limit
	if effective <= 0 {
		effective = DefaultSupervisorWatchClaudeLimitFallback
	}
	if live <= effective {
		return nil
	}
	return []SupervisorWatchFinding{{
		Kind: SupervisorWatchClaudeOver, Subject: SupervisorWatchClaudeOverSubject,
		Text: SupervisorWatchClaudeOverText(live, limit),
	}}
}

// CheckLedgerMismatch flags a pool with fewer leases than live workers; extra leases are not a finding.
func (c *SupervisorWatchCapacity) CheckLedgerMismatch() []SupervisorWatchFinding {
	if c == nil || c.Source == nil {
		return nil
	}
	families := c.Source.LiveWorkerFamilies()
	held := map[string]int{}
	for _, p := range c.pools() {
		held[p.Name] = p.Held
	}
	var out []SupervisorWatchFinding
	for _, lp := range supervisorWatchLedgerPools {
		live := supervisorWatchCountFamily(families, lp.family)
		if live <= held[lp.pool] {
			continue
		}
		out = append(out, SupervisorWatchFinding{
			Kind: SupervisorWatchLedgerMismatch, Subject: lp.pool,
			Text: SupervisorWatchLedgerMismatchText(lp.pool, held[lp.pool], live),
		})
	}
	return out
}

func supervisorWatchCountFamily(families []string, want string) int {
	n := 0
	for _, f := range families {
		if f == want {
			n++
		}
	}
	return n
}

// supervisorWatchCapacityView reads the manager's ledger and sessions; an unnamed family is "".
type supervisorWatchCapacityView struct{ m *Manager }

func (v supervisorWatchCapacityView) CapacityPools() []capacity.PoolStatus {
	if v.m == nil {
		return nil
	}
	led := v.m.Capacity()
	if led == nil {
		return nil
	}
	pools := led.Snapshot().Pools
	sort.Slice(pools, func(i, j int) bool { return pools[i].Name < pools[j].Name })
	return pools
}

func (v supervisorWatchCapacityView) LiveWorkerFamilies() []string {
	if v.m == nil {
		return nil
	}
	v.m.mu.Lock()
	listFn, backendFn := v.m.sessionListerFn, v.m.sessionBackend
	v.m.mu.Unlock()
	if listFn == nil || backendFn == nil {
		return nil
	}
	var out []string
	for _, s := range listFn() {
		if !s.Alive || !isTaskWorkerSession(s) {
			continue
		}
		family, _ := backendFn(s.ID)
		out = append(out, strings.TrimSpace(family))
	}
	return out
}
