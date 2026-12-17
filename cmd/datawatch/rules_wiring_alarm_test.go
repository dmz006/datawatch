package main

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/session"
)

// docs/howto/requests.md, rules requests: the daemon's alarm is listed in the delivery list.
func TestStartRequestRulesListsTheAlarm(t *testing.T) {
	cfg := &config.Config{DataDir: t.TempDir()}
	sessions := wireTestManager(t, cfg)
	engine, err := delivery.New(delivery.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	mark := delivery.RulesStartMark{At: time.Now().Add(-time.Hour), Versions: map[string]string{}}
	if err := (rulesStartFile{dir: filepath.Join(cfg.DataDir, rulesDir)}).Save(mark); err != nil {
		t.Fatal(err)
	}
	for i := range 51 {
		id := fmt.Sprintf("s%02d", i)
		if err := sessions.SaveSession(&session.Session{ID: id, FullID: "h-" + id, LaunchRole: "supervisor",
			State: session.StateRunning, CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	raised := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	startRequestRules(ctx, deliveryDeps{cfg: cfg, sessions: sessions, firstPassDelay: time.Millisecond,
		alert: func(alertspkg.Notice) { raised <- struct{}{} }}, &fakeRulesRequests{}, engine)
	select {
	case <-raised:
	case <-time.After(30 * time.Second):
		t.Fatal("no alert for 51 due sessions")
	}
	for _, en := range engine.Report().Items {
		if en.Key == "alarm:requests_rules_over_limit:raised" {
			return
		}
	}
	t.Fatal("the alarm is not in the delivery list")
}
