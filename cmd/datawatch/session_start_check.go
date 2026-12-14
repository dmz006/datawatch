package main

import (
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

func (d *daemonSessions) startCheck(sessionID string, limit time.Duration, launchedAt, lastLife time.Time) autonomouspkg.StartCheck {
	return autonomouspkg.NewScreenStartCheck(sessionID, d.mgr.CapturePaneVisible, limit, launchedAt, lastLife)
}
