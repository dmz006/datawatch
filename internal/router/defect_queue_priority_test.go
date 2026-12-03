package router

import "testing"

// Source: docs/howto/automata-defect-queue.md, "Leaving the priority out" (comm verb sends a priority only when typed).
func TestDefectIntakeCommSendsPriorityOnlyWhenTyped(t *testing.T) {
	var calls []defectCall
	r := defectFake(t, `{"route":"new_batch"}`, &calls)
	r.HandleTestMessage("autonomous defect-intake button broken project=web")
	r.HandleTestMessage("autonomous defect-intake button broken project=web priority=0")
	if len(calls) != 2 {
		t.Fatalf("calls = %+v", calls)
	}
	if v, sent := calls[0].body["priority"]; sent {
		t.Fatalf("priority %v sent although none was typed", v)
	}
	if v := calls[1].body["priority"]; v != float64(0) {
		t.Fatalf("priority=0 sent as %v", v)
	}
}
