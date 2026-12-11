package main

import (
	"os"
	"strings"
	"testing"
)

// A signalled worker waits up to the grace, and its commit after that, while
// the session still reads running. The automaton wait loop must leave it alone
// on every tick before any detector or attempt limit can end it as stuck.
func TestWaitLoopLeavesASignalledWorkerAlone(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	loop := strings.Index(s, "\t\t\twaitLoop:\n")
	if loop < 0 {
		t.Fatal("the worker wait loop was not found")
	}
	body := s[loop:]
	guard := strings.Index(body, "if finishFacts, ferr := engineSessions.Facts(ctx, sessionfacts.Handle{ID: task.SessionID}); ferr == nil && finishFacts.State.FinishSignalled.Set {")
	if guard < 0 {
		t.Fatal("the wait loop does not check for a finish signal")
	}
	for _, later := range []string{"ExtractAwaitExternalCondition(", "attemptW.check(", "nudge.Step(", "decomposeWaitingInputTick(", "decideWorkerStall(", "exitSilenceTick("} {
		at := strings.Index(body, later)
		if at < 0 {
			t.Fatalf("%q not found in the wait loop", later)
		}
		if at < guard {
			t.Errorf("%q runs before the finish signal check", later)
		}
	}
}

// Every worker that gets the full task text, and every typed TUI task, is told
// how to signal. The completion line stays the last thing asked for.
func TestWorkersAreToldHowToSignal(t *testing.T) {
	full := buildLightweightOrFullHarnessBlock(false)
	if !strings.Contains(full, finishSignalInstruction) {
		t.Fatalf("the full task block does not carry the finish signal instruction: %s", full)
	}
	if strings.Index(full, finishSignalInstruction) > strings.Index(full, "Finish with a line: DATAWATCH_COMPLETE:") {
		t.Error("the completion line must still be asked for last")
	}
	for _, want := range []string{"$DATAWATCH_FINISH_FILE", "does not mark the work done"} {
		if !strings.Contains(finishSignalInstruction, want) {
			t.Errorf("instruction lacks %q", want)
		}
	}
	if got := tuiTaskSuffix(); !strings.Contains(got, finishSignalInstruction) ||
		!strings.HasSuffix(got, "DATAWATCH_COMPLETE: <one-sentence summary of what was done, used as the commit message>") {
		t.Errorf("typed task suffix = %q", got)
	}
}
