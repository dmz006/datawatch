package main

import (
	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

// An interface, not the engine's manager, so a test can see what the daemon hands it.
type engineSessionHooks interface {
	engineSetters
	SetSessionStartCheckFn(autonomouspkg.NewStartCheckFn)
}

func wireSessionSetters(engine engineSessionHooks, s *daemonSessions) {
	wireEngineSessions(engine, s)
	engine.SetSessionStartCheckFn(s.startCheck)
}
