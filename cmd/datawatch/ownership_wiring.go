package main

import (
	"fmt"

	auditpkg "github.com/dmz006/datawatch/internal/audit"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/llm/scratch"
	"github.com/dmz006/datawatch/internal/ownership"
)

// With no ledger set every registration does nothing, so a failed open only warns.
func wireOwnershipLedger(cfg *config.Config, encKey []byte, auditLog *auditpkg.Log) {
	opts := ownership.Options{Machine: cfg.Hostname}
	if auditLog != nil {
		opts.Audit = func(action, subject string, details map[string]any) {
			actor, _ := details["actor"].(string)
			_ = auditLog.Write(auditpkg.Entry{Actor: actor, Action: action, Subject: subject, Details: details})
		}
	}
	ledger, err := ownership.Open(expandHome(cfg.DataDir), encKey, opts)
	if err != nil {
		fmt.Printf("[warn] ownership ledger is off: %v\n", err)
		return
	}
	scratch.SetCleanupMode(func() string { return cfg.Autonomous.Automation.EffectiveCleanupMode() })
	ownership.SetDefault(ledger)
}
