package session

import (
	"context"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// Source: docs/operations.md "Ownership ledger": the daemon boot sets the retention that new session folder rows end by.
func TestStartOneShotReaperSetsRowRetentionFromConfig(t *testing.T) {
	b, _, _ := rddSetup(t, "", "")
	b.cfg = &config.Config{}
	b.cfg.Session.SessionRetentionDays = 45
	rowRetentionDays.Store(0)
	t.Cleanup(func() { rowRetentionDays.Store(defaultSessionRetentionDays) })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		b.WaitBackground()
	})

	b.StartOneShotReaper(ctx)

	if got := rowRetentionDays.Load(); got != 45 {
		t.Fatalf("row retention days = %d, want 45 from the config", got)
	}
}
