// Rule changes as requests (delivery job 6); the recipients and rule text are
// in rules_recipients.go.

package main

import (
	"context"
	"log"
	"path/filepath"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/session"
)

// requestRulesVersion names the rules version of a scope. Only a session
// scope with a launch role has one; anything else gives "".
func requestRulesVersion(d deliveryDeps) func(delivery.Scope) string {
	if d.sessions == nil || d.cfg == nil {
		return nil
	}
	return rulesVersionOf(d.sessions.GetSession, supervisorRulesSource{cfg: d.cfg}, d.cfg)
}

func rulesVersionOf(get func(string) (*session.Session, bool), src rulesTextSource, cfg *config.Config) func(delivery.Scope) string {
	return func(sc delivery.Scope) string {
		if sc.Kind != delivery.ScopeSession {
			return ""
		}
		s, ok := get(sc.ID)
		if !ok || s.FullID != sc.ID || s.LaunchRole == "" {
			return ""
		}
		b, err := rulesBundleOf(context.Background(), src, cfg, s.LaunchRole, s.ProjectDir)
		if err != nil {
			return ""
		}
		return b.Version
	}
}

// startRequestRules runs one rules pass per delivery interval, once the store
// is open.
func startRequestRules(ctx context.Context, d deliveryDeps, reqs delivery.RulesRequests, list *delivery.Engine) {
	if d.sessions == nil || d.cfg == nil {
		return
	}
	pass := delivery.RulesPass{
		Start: rulesStartFile{dir: filepath.Join(expandHome(d.cfg.DataDir), rulesDir)},
		Recipients: rulesRecipients{
			list: d.sessions.ListSessions, requests: reqs, src: supervisorRulesSource{cfg: d.cfg}, cfg: d.cfg,
		},
		Requests: reqs,
		Alarm:    &rulesAlarm{list: list, alert: d.alert},
		Now:      time.Now,
	}
	delay := d.firstPassDelay
	if delay == 0 {
		delay = deliveryFirstPassDelay
	}
	interval := d.cfg.Delivery.Interval()
	go func() {
		t := time.NewTimer(delay)
		defer t.Stop()
		last := ""
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			line := ""
			if res, err := delivery.RunRulesPass(ctx, pass); err != nil {
				line = err.Error()
			} else if res.Created > 0 {
				log.Printf("[delivery] rules: %d new rules requests, %d waiting", res.Created, res.Waiting)
			}
			// Logged when it changes. Errors hold IDs and codes only.
			if line != last && line != "" {
				log.Printf("[delivery] rules: %s", line)
			}
			last = line
			t.Reset(interval)
		}
	}()
}
