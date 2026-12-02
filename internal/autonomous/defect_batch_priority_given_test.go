package autonomous

import (
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// Source: docs/howto/automata-defect-queue.md, "Leaving the priority out" (a batch pins only from the defects given a priority).
func TestBatchPriorityUsesOnlyGivenMembers(t *testing.T) {
	unset := QueueDefect{ID: "a", Priority: 80, NoPriority: true}
	low := QueueDefect{ID: "b", Priority: 5}
	high := QueueDefect{ID: "c", Priority: 40}

	none := DefectBatch{Defects: []QueueDefect{unset}}
	none.RecomputePriority()
	if none.HasExplicitPriority() || none.Priority != 0 {
		t.Fatalf("no given member: priority %d explicit %v, want 0 unpinned", none.Priority, none.HasExplicitPriority())
	}

	mixed := DefectBatch{Defects: []QueueDefect{unset, low, high}}
	mixed.RecomputePriority()
	if !mixed.HasExplicitPriority() || mixed.Priority != 40 {
		t.Fatalf("mixed highest: priority %d explicit %v, want 40 pinned", mixed.Priority, mixed.HasExplicitPriority())
	}

	first := DefectBatch{PriorityRule: config.DefectPriorityFirstMember, Defects: []QueueDefect{unset, low, high}}
	first.RecomputePriority()
	if first.Priority != 5 {
		t.Fatalf("mixed first_member: priority %d, want the first given member 5", first.Priority)
	}
}
