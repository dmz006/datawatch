// Doer requests for findings (design piece 17). Shadow: a request is made and
// the decision to start a doer is logged; no session is started.

package main

import (
	"log"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/supervisorloop"
)

// wireDoerRequests lets the supervisor watch pass ask for one doer request per
// finding key, addressed to the project.
func wireDoerRequests(m *autonomous.Manager, reqs *delivery.Requests, project string) {
	m.SetSupervisorWatchDoer(delivery.NewDoerRequestStore(reqs, project), func(d supervisorloop.DoerDecision) {
		log.Printf("[doer] shadow: would start a doer for finding %q (request %s)", d.FindingKey, d.RequestID)
	})
}

var _ = wireDoerRequests
