package main

import (
	"fmt"
	"path/filepath"

	"github.com/dmz006/datawatch/internal/statuslog"
)

// One file takes one open log, and every entry names its level, so the stores share it.
const statusHistoryFile = "status-history.log"

// openStatusHistory returns a nil log if it cannot open one: the daemon then
// runs without history. The returned close is safe to call either way.
func openStatusHistory(dataDir string, encKey []byte) (*statuslog.Log, func()) {
	l, err := statuslog.Open(filepath.Join(dataDir, statusHistoryFile), encKey)
	if err != nil {
		fmt.Printf("[warn] status history is off: %v\n", err)
		return nil, func() {}
	}
	return l, func() {
		if err := l.Close(); err != nil {
			fmt.Printf("[warn] status history close: %v\n", err)
		}
	}
}
