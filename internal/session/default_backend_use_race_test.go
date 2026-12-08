package session

import (
	"testing"

	"github.com/dmz006/datawatch/internal/llm"
)

// docs/llm-backends.md, "Selecting a backend": the default is switched while starts run,
// and a start that must check a model use reads it. Run with -race.
func TestSwitchedDefaultBackendIsReadSafelyByTheUseCheck(t *testing.T) {
	mgr, fake := newTestManagerWithFake(t)
	var launched []string
	llm.Register(liveDefaultBackend{"use-race-first", &launched, fake})
	llm.Register(liveDefaultBackend{"use-race-second", &launched, fake})
	if err := mgr.SwitchDefaultBackend("use-race-first"); err != nil {
		t.Fatal(err)
	}
	mgr.SetUseCheck(func(_, _, _ string) error { return nil })

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 50; i++ {
			_ = mgr.SwitchDefaultBackend("use-race-second")
		}
	}()
	for i := 0; i < 50; i++ {
		if err := mgr.CheckRequiredUse(&StartOptions{RequireUse: UseTaskWork}); err != nil {
			t.Error(err)
		}
	}
	<-done
}
