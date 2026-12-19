package main

import (
	"context"
	"fmt"
	"sync"

	"github.com/dmz006/datawatch/internal/channel"
	"github.com/dmz006/datawatch/internal/session"
)

// The cleanup of old channel entries runs beside the start and after each claude-code launch (a crash
// leaves entries); only one pass runs at a time, and a pass asked for meanwhile is skipped.
var channelMCPCleanup struct {
	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	running bool
}

func startChannelMCPCleanup(usingGoBridge bool, hostname string, isLive func(string) bool) {
	ctx, cancel := context.WithCancel(context.Background())
	channelMCPCleanup.mu.Lock()
	channelMCPCleanup.ctx, channelMCPCleanup.cancel = ctx, cancel
	channelMCPCleanup.mu.Unlock()
	runChannelMCPCleanup(func(ctx context.Context) {
		channel.CleanupStaleRegistrations(ctx, usingGoBridge, hostname, isLive)
	})
}

func liveChannelSession(lookup func(string) (*session.Session, bool)) func(string) bool {
	return func(fullID string) bool {
		sess, ok := lookup(fullID)
		return ok && !sess.State.IsTerminal()
	}
}

func reconcileChannelEntriesAfterLaunch(hostname string, isLive func(string) bool) {
	runChannelMCPCleanup(func(ctx context.Context) {
		channel.ReconcileSessionEntries(ctx, hostname, isLive)
	})
}

func runChannelMCPCleanup(pass func(context.Context)) {
	channelMCPCleanup.mu.Lock()
	defer channelMCPCleanup.mu.Unlock()
	if channelMCPCleanup.ctx == nil || channelMCPCleanup.running {
		return
	}
	ctx, done := channelMCPCleanup.ctx, make(chan struct{})
	channelMCPCleanup.running, channelMCPCleanup.done = true, done
	go func() {
		defer func() {
			channelMCPCleanup.mu.Lock()
			channelMCPCleanup.running = false
			channelMCPCleanup.mu.Unlock()
			close(done)
		}()
		defer func() {
			if p := recover(); p != nil {
				fmt.Printf("[channel] MCP registration cleanup panic (recovered): %v\n", p)
			}
		}()
		pass(ctx)
	}()
}

// stopChannelMCPCleanup ends a running cleanup, and its claude call, and waits
// for it. It is safe at any time and more than once. Every path that ends or
// replaces the daemon calls it: syscall.Exec and os.Exit run no deferred call.
func stopChannelMCPCleanup() {
	channelMCPCleanup.mu.Lock()
	cancel, done := channelMCPCleanup.cancel, channelMCPCleanup.done
	channelMCPCleanup.ctx = nil
	channelMCPCleanup.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	if done != nil {
		<-done
	}
}
