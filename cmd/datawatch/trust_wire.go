package main

import (
	"log"
	"path/filepath"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/trust"
)

var trustLevels *trust.Store

func openTrustLevels(cfg *config.Config, key *delivery.StoreKey) {
	path := filepath.Join(expandHome(cfg.DataDir), delivery.HeartbeatDir, "trust.rec")
	trustLevels = trust.Open(path, key.Key(), key.AdoptPlain(), key.Commit)
	if err := trustLevels.Fault(); err != nil {
		log.Printf("[trust] %s is left as it is, so every trust level reads record_only: %v", path, err)
	}
}
