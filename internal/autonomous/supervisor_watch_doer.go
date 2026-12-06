package autonomous

import (
	"context"
	"sync"

	"github.com/dmz006/datawatch/internal/supervisorloop"
)

// supervisorWatchDoers holds each Manager's doer request path, off the Manager
// struct so the pass can ask for one without a new field there.
var supervisorWatchDoers sync.Map // *Manager -> supervisorWatchDoer

type supervisorWatchDoer struct {
	reqs   supervisorloop.DoerRequests
	record func(supervisorloop.DoerDecision)
}

// SetSupervisorWatchDoer installs the request store and the record of start
// decisions; a nil store removes them.
func (m *Manager) SetSupervisorWatchDoer(reqs supervisorloop.DoerRequests, record func(supervisorloop.DoerDecision)) {
	if m == nil {
		return
	}
	if reqs == nil {
		supervisorWatchDoers.Delete(m)
		return
	}
	supervisorWatchDoers.Store(m, supervisorWatchDoer{reqs: reqs, record: record})
}

// supervisorWatchRequestDoer asks for a doer request for a finding that just
// opened; a failure is dropped, the next opening asks again.
func (m *Manager) supervisorWatchRequestDoer(rec *SupervisorWatchFinding) {
	v, ok := supervisorWatchDoers.Load(m)
	if !ok || rec == nil {
		return
	}
	d := v.(supervisorWatchDoer)
	_, _ = supervisorloop.RequestDoer(context.Background(), d.reqs, d.record,
		supervisorloop.DoerFinding{Kind: string(rec.Kind), Key: rec.Key(), Detail: rec.Text})
}
