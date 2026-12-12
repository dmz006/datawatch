package delivery

import (
	"context"

	"github.com/dmz006/datawatch/internal/supervisorloop"
)

const DoerFindingSource = "finding"

// DoerRequestStore is the request store as the doer path of a project sees it.
// The state of its requests is the only record of what is open.
type DoerRequestStore struct {
	reqs    *Requests
	project string
}

var _ supervisorloop.DoerRequests = (*DoerRequestStore)(nil)

func NewDoerRequestStore(reqs *Requests, project string) *DoerRequestStore {
	return &DoerRequestStore{reqs: reqs, project: project}
}

func (d *DoerRequestStore) source(findingKey string) SourceRef {
	return SourceRef{Type: DoerFindingSource, ID: "k-" + KeyHash(findingKey)[:32]}
}

// condition names the finding's condition in the request store: it holds while
// the finding reports, and its request is saved in the same write.
func (d *DoerRequestStore) condition(findingKey string) string {
	return "finding-" + KeyHash(findingKey)[:32]
}

func (d *DoerRequestStore) forFinding(key string) []Request {
	src := d.source(key)
	var out []Request
	for _, r := range d.reqs.Requests(RequestFilter{Role: RoleDoer}) {
		if r.Source == src {
			out = append(out, r)
		}
	}
	return out
}

func (d *DoerRequestStore) OpenFor(_ context.Context, key string) (bool, error) {
	for _, r := range d.forFinding(key) {
		if !r.State.Closed() {
			return true, nil
		}
	}
	return false, nil
}

// Create makes the doer request for a finding the first time its condition
// holds; a failed save leaves the condition unset, so the next pass asks again.
func (d *DoerRequestStore) Create(ctx context.Context, role string, f supervisorloop.DoerFinding) (string, error) {
	src := d.source(f.Key)
	v, fired, err := d.reqs.Observe(ctx, Condition{
		ID:    d.condition(f.Key),
		Holds: true,
		Request: func(int) CreateInput {
			return CreateInput{
				Kind:    ReqAsk,
				Role:    Role(role),
				Scope:   Scope{Kind: ScopeProject, ID: d.project},
				Source:  src,
				Content: RequestContent{Ask: "doer for finding " + f.Kind + ": " + f.Detail},
			}
		},
	})
	if err != nil || !fired {
		return "", err
	}
	return v.ID, nil
}

// Release clears the condition when the finding resolves.
func (d *DoerRequestStore) Release(ctx context.Context, key string) error {
	_, _, err := d.reqs.Observe(ctx, Condition{ID: d.condition(key), Holds: false})
	return err
}
