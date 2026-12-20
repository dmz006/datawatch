package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/session"
)

func resetChannelCleanup(t *testing.T) {
	t.Helper()
	stopChannelMCPCleanup()
	channelMCPCleanup.mu.Lock()
	channelMCPCleanup.cancel, channelMCPCleanup.done, channelMCPCleanup.ctx, channelMCPCleanup.running = nil, nil, nil, false
	channelMCPCleanup.mu.Unlock()
	t.Cleanup(func() { stopChannelMCPCleanup() })
}

func armChannelCleanup() {
	ctx, cancel := context.WithCancel(context.Background())
	channelMCPCleanup.mu.Lock()
	channelMCPCleanup.ctx, channelMCPCleanup.cancel = ctx, cancel
	channelMCPCleanup.mu.Unlock()
}

// Source: docs/operations.md "MCP Channel Cleanup": only one pass runs at a time, a pass asked for while one
// runs is skipped, a pass before the daemon's start (or after its stop) does not run, and a panic is recovered.
func TestRunChannelMCPCleanupOnePassAtATime(t *testing.T) {
	resetChannelCleanup(t)
	var ran atomic.Int32
	runChannelMCPCleanup(func(context.Context) { ran.Add(1) })
	if channelMCPCleanup.done != nil {
		<-channelMCPCleanup.done
	}
	if ran.Load() != 0 {
		t.Fatal("a pass ran before the daemon armed the cleanup")
	}
	armChannelCleanup()
	release := make(chan struct{})
	runChannelMCPCleanup(func(context.Context) { ran.Add(1); <-release })
	runChannelMCPCleanup(func(context.Context) { ran.Add(10) }) // asked for while the first runs
	close(release)
	channelMCPCleanup.mu.Lock()
	done := channelMCPCleanup.done
	channelMCPCleanup.mu.Unlock()
	<-done
	if ran.Load() != 1 {
		t.Fatalf("passes run = %d, want only the first", ran.Load())
	}
	runChannelMCPCleanup(func(context.Context) { panic("boom") })
	channelMCPCleanup.mu.Lock()
	done = channelMCPCleanup.done
	channelMCPCleanup.mu.Unlock()
	<-done
	channelMCPCleanup.mu.Lock()
	running := channelMCPCleanup.running
	channelMCPCleanup.mu.Unlock()
	if running {
		t.Error("a panicking pass left the cleanup marked as running")
	}
	runChannelMCPCleanup(func(context.Context) { ran.Add(100) }) // a pass after a panic runs
	channelMCPCleanup.mu.Lock()
	done = channelMCPCleanup.done
	channelMCPCleanup.mu.Unlock()
	<-done
	if ran.Load() != 101 {
		t.Errorf("passes run = %d, want 101", ran.Load())
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": the stop cancels a running pass and waits for it.
func TestStopChannelMCPCleanupEndsARunningPass(t *testing.T) {
	resetChannelCleanup(t)
	armChannelCleanup()
	started, ended, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	runChannelMCPCleanup(func(ctx context.Context) {
		close(started)
		<-ctx.Done()
		<-release // the pass outlives its cancellation until the test lets it go
		close(ended)
	})
	<-started
	stopped := make(chan struct{})
	go func() { stopChannelMCPCleanup(); close(stopped) }()
	select {
	case <-stopped:
		t.Fatal("the stop returned while the pass was still running")
	case <-time.After(100 * time.Millisecond): // a bounded wait for a call that must not return yet
	}
	close(release)
	<-stopped
	<-ended
	stopChannelMCPCleanup() // safe more than once
	var ran atomic.Int32
	runChannelMCPCleanup(func(context.Context) { ran.Add(1) })
	channelMCPCleanup.mu.Lock()
	done := channelMCPCleanup.done
	channelMCPCleanup.mu.Unlock()
	<-done
	if ran.Load() != 0 {
		t.Error("a pass ran after the stop")
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": the cleanup treats a session as live while the manager
// knows it and it is not in a terminal state.
func TestLiveChannelSession(t *testing.T) {
	known := map[string]*session.Session{
		"h-ab12": {ID: "ab12", FullID: "h-ab12", State: session.StateRunning},
		"h-cd34": {ID: "cd34", FullID: "h-cd34", State: session.StateComplete},
	}
	isLive := liveChannelSession(func(id string) (*session.Session, bool) { s, ok := known[id]; return s, ok })
	if !isLive("h-ab12") || isLive("h-cd34") || isLive("h-zzzz") {
		t.Errorf("live=%v done=%v unknown=%v", isLive("h-ab12"), isLive("h-cd34"), isLive("h-zzzz"))
	}
}

// Source: docs/operations.md "MCP Channel Cleanup": the passes after start and after a launch run the
// cleanup and the reconcile; with no claude binary and no user config each finds nothing and ends.
func TestStartAndReconcilePassesRunAndEnd(t *testing.T) {
	resetChannelCleanup(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	for _, run := range []func(){
		func() { startChannelMCPCleanup(false, "h", func(string) bool { return false }) },
		func() { reconcileChannelEntriesAfterLaunch("h", func(string) bool { return false }) },
	} {
		run()
		channelMCPCleanup.mu.Lock()
		done := channelMCPCleanup.done
		channelMCPCleanup.mu.Unlock()
		if done == nil {
			t.Fatal("the pass was not started")
		}
		<-done
	}
}
