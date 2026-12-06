package supervisorloop

import (
	"context"
	"errors"
)

// DoerRole is the role core addresses a finding's request to.
const DoerRole = "doer"

// DoerFinding is the part of a recorded finding the doer path needs.
type DoerFinding struct {
	Kind   string
	Key    string
	Detail string
}

// DoerRequests is the request store as the doer path sees it.
type DoerRequests interface {
	OpenFor(ctx context.Context, key string) (bool, error)
	Create(ctx context.Context, role string, f DoerFinding) (string, error)
}

// DoerDecision is one decision to start a doer for a finding.
type DoerDecision struct {
	FindingKey string
	RequestID  string
	WouldStart bool
}

// RequestDoer makes one doer request per finding key, none while one is open.
// Shadow: no session starts; the decision to start is only recorded.
func RequestDoer(ctx context.Context, reqs DoerRequests, record func(DoerDecision), f DoerFinding) (DoerDecision, error) {
	d := DoerDecision{FindingKey: f.Key}
	if reqs == nil || f.Key == "" || f.Kind == "" {
		return d, errors.New("doer request: a finding needs a kind, a key and a request store")
	}
	open, err := reqs.OpenFor(ctx, f.Key)
	if err != nil || open {
		return d, err
	}
	id, err := reqs.Create(ctx, DoerRole, f)
	if err != nil {
		return d, err
	}
	d.RequestID, d.WouldStart = id, true
	if record != nil {
		record(d)
	}
	return d, nil
}
