package session

import (
	"context"
	"errors"
	"testing"

	"github.com/dmz006/datawatch/internal/llm"
)

// internal/session/use_check.go: a checked start never launches what the check refuses,
// also when the default backend is switched while the start waits for capacity.
func TestStartChecksUseAgainAfterTheCapacityWait(t *testing.T) {
	mgr, fake := newTestManagerWithFake(t)
	var launched []string
	llm.Register(liveDefaultBackend{"wait-allowed", &launched, fake})
	llm.Register(liveDefaultBackend{"wait-refused", &launched, fake})
	if err := mgr.SwitchDefaultBackend("wait-allowed"); err != nil {
		t.Fatal(err)
	}
	refusal := errors.New("the model entry does not allow task work")
	mgr.SetUseCheck(func(_, launches, _ string) error {
		if launches == "wait-refused" {
			return refusal
		}
		return nil
	})
	released := 0
	mgr.SetStartAdmitter(func(context.Context, StartAdmission) (func(), func(string), error) {
		return func() { released++ }, func(string) {}, mgr.SwitchDefaultBackend("wait-refused")
	})

	_, err := mgr.Start(context.Background(), "echo hi", "", t.TempDir(), &StartOptions{RequireUse: UseTaskWork})
	if !errors.Is(err, refusal) || len(launched) != 0 || released != 1 {
		t.Fatalf("err = %v, launched %v, released %d; want the refusal, nothing launched, one release", err, launched, released)
	}
}
