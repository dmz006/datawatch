package supervisorloop

import "context"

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

// RequestDoer makes at most one doer request per finding key.
func RequestDoer(ctx context.Context, reqs DoerRequests, record func(DoerDecision), f DoerFinding) (DoerDecision, error) {
	return DoerDecision{FindingKey: f.Key}, nil
}
