package supervisorloop

import (
	"context"
	"errors"
)

const DoerRole = "doer"

type DoerFinding struct {
	Kind   string
	Key    string
	Detail string
}

type DoerRequests interface {
	OpenFor(ctx context.Context, key string) (bool, error)
	// Create asks the doer once while the finding reports; it returns "" when
	// an earlier request still holds the finding's condition.
	Create(ctx context.Context, role string, f DoerFinding) (string, error)
	// Release clears the condition once the finding no longer reports, so the
	// next sighting asks again.
	Release(ctx context.Context, key string) error
}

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
	if err != nil || id == "" {
		return d, err
	}
	d.RequestID, d.WouldStart = id, true
	if record != nil {
		record(d)
	}
	return d, nil
}

// ReleaseDoer clears the finding's condition when the finding resolves.
func ReleaseDoer(ctx context.Context, reqs DoerRequests, key string) error {
	if reqs == nil || key == "" {
		return nil
	}
	return reqs.Release(ctx, key)
}
