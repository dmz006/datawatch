package autonomous

import "testing"

// TestQueuedAndRevisionTextsSayWhatHappens pins the two lifecycle event
// descriptions to text that says only what really happens: nothing plans a
// revisions-asked Automaton again by itself (the operator starts a new plan,
// or approves the plan as it is), and no separate queue holds a queued task.
func TestQueuedAndRevisionTextsSayWhatHappens(t *testing.T) {
	want := map[string]string{
		PRDStatusKind(PRDRevisionsAsked): "Revisions were requested. Nothing plans it again by itself: you start a new plan, or approve the plan as it is.",
		TaskStatusKind(TaskQueued):        "A task was marked queued. No separate queue holds it; it waits to be picked up.",
	}
	got := map[string]string{}
	for _, e := range ListEventKinds() {
		got[e.Kind] = e.Description
	}
	for kind, wantText := range want {
		text, ok := got[kind]
		if !ok {
			t.Errorf("%s: kind not found in ListEventKinds()", kind)
			continue
		}
		if text != wantText {
			t.Errorf("%s: description is %q, want %q", kind, text, wantText)
		}
	}
}
