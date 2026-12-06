package autonomous

import (
	"fmt"
	"strings"

	"github.com/dmz006/datawatch/internal/capacity"
)

// VerifierSlots is the verifier capacity: the slots the ledger admits verifier
// sessions on, how many are taken and how many are free.
type VerifierSlots struct {
	Total int `json:"total"`
	InUse int `json:"in_use"`
	Free  int `json:"free"`
}

// A node-verify pool with no limit is no verifier pool (see capacity.VerifierPool);
// held slots past the limit count as the limit.
func verifierSlotsFromStatus(st capacity.Status) VerifierSlots {
	var v VerifierSlots
	prefix := capacity.VerifierPool("")
	for _, p := range st.Pools {
		if !strings.HasPrefix(p.Name, prefix) || p.Limit <= 0 {
			continue
		}
		used := min(p.Held+p.External, p.Limit)
		v.Total += p.Limit
		v.InUse += used
		v.Free += p.Limit - used
	}
	return v
}

// VerifierSlots reports the verifier slots from the admission ledger; zero
// slots when no ledger is wired.
func (m *Manager) VerifierSlots() VerifierSlots {
	if m == nil {
		return VerifierSlots{}
	}
	led := m.Capacity()
	if led == nil {
		return VerifierSlots{}
	}
	return verifierSlotsFromStatus(led.Snapshot())
}

// Text is the one line the text surfaces print for the slots.
func (v VerifierSlots) Text() string {
	if v.Total == 0 {
		return "none"
	}
	return fmt.Sprintf("%d total, %d in use, %d free", v.Total, v.InUse, v.Free)
}
