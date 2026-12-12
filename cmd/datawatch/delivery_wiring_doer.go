package main

import (
	"log"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/supervisorloop"
)

func wireDoerRequests(m *autonomous.Manager, reqs *delivery.Requests, project string) {
	m.SetSupervisorWatchDoer(delivery.NewDoerRequestStore(reqs, project), func(d supervisorloop.DoerDecision) {
		log.Printf("[doer] shadow: would start a doer for finding %q (request %s)", d.FindingKey, d.RequestID)
	})
}

var _ = wireDoerRequests
