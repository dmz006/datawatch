package reqsource

import (
	"strings"
	"testing"
)

func TestSrcExitNotifySecondFiringIsANewRequest(t *testing.T) {
	in := ExitNotifyInput{HookID: "h-1", EndedSessionID: "s-1", EndedSessionName: "worker",
		Number: 1, TargetSessionID: "t-1", TargetLive: true}
	first, err := BuildExitNotifyAsk(in)
	if err != nil {
		t.Fatal(err)
	}
	in.Number = 2
	second, err := BuildExitNotifyAsk(in)
	if err != nil {
		t.Fatal(err)
	}
	if first.Key == second.Key || !strings.HasSuffix(second.Key, ":2") {
		t.Fatalf("keys %q and %q, want a different request for the second firing", first.Key, second.Key)
	}
}
