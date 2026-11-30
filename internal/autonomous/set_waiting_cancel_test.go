package autonomous

import "testing"

// A cancel that lands between a wait's own cancel check and its status write
// must stand: setWaiting leaves a cancelled task untouched.
func TestSetWaitingLeavesACancelledTaskCancelled(t *testing.T) {
	m, _, _, _ := apiFixture(t)
	prd := newPRDWithTasks(t, m, 1)
	cur, _ := m.Store().GetPRD(prd.ID)
	task := cur.Story[0].Tasks[0]
	m.store.MutateTask(task.ID, func(c *Task) { c.Status = TaskCancelled })

	m.setWaiting(&task, "slots full")

	got := taskSnapshot(t, m, task.ID)
	if got.Status != TaskCancelled || got.WaitReason != "" {
		t.Fatalf("status=%s wait_reason=%q, want the cancel to stand with no wait reason", got.Status, got.WaitReason)
	}
}
