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

// The pass asks on every sighting; the store's condition keeps it to one
// request per episode, so a failed create is tried again on the next pass.
func (m *Manager) supervisorWatchRequestDoer(rec *SupervisorWatchFinding) {
	v, ok := supervisorWatchDoers.Load(m)
	if !ok || rec == nil {
		return
	}
	d := v.(supervisorWatchDoer)
	_, _ = supervisorloop.RequestDoer(context.Background(), d.reqs, d.record,
		supervisorloop.DoerFinding{Kind: string(rec.Kind), Key: rec.Key(), Subject: rec.Subject, Detail: rec.Text})
}

func (m *Manager) supervisorWatchReleaseDoer(key string) {
	v, ok := supervisorWatchDoers.Load(m)
	if !ok {
		return
	}
	_ = supervisorloop.ReleaseDoer(context.Background(), v.(supervisorWatchDoer).reqs, key)
}
