package delivery

import (
	"context"
	"strconv"

	"github.com/dmz006/datawatch/internal/supervisorloop"
)

// DoerFindingSource is the source type of a request made for a finding.
const DoerFindingSource = "finding"

// DoerRequestStore is the request store as the doer path of a project sees it.
// The state of its requests is the only record of what is open.
type DoerRequestStore struct {
	reqs    *Requests
	project string
}

var _ supervisorloop.DoerRequests = (*DoerRequestStore)(nil)

// NewDoerRequestStore addresses doer requests to the project.
func NewDoerRequestStore(reqs *Requests, project string) *DoerRequestStore {
	return &DoerRequestStore{reqs: reqs, project: project}
}

func (d *DoerRequestStore) source(findingKey string) SourceRef {
	return SourceRef{Type: DoerFindingSource, ID: "k-" + KeyHash(findingKey)[:32]}
}

// forFinding lists every request made for the finding key, in any state.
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

// OpenFor reports whether a request for the finding key is not yet closed.
func (d *DoerRequestStore) OpenFor(_ context.Context, key string) (bool, error) {
	for _, r := range d.forFinding(key) {
		if !r.State.Closed() {
			return true, nil
		}
	}
	return false, nil
}

// Create makes the request for the finding. Its key counts the requests the
// finding already had, so a closed one never blocks the next.
func (d *DoerRequestStore) Create(ctx context.Context, role string, f supervisorloop.DoerFinding) (string, error) {
	n := len(d.forFinding(f.Key)) + 1
	src := d.source(f.Key)
	key, err := OccurrenceKey("finding", src.ID, strconv.Itoa(n))
	if err != nil {
		return "", err
	}
	v, _, err := d.reqs.Create(ctx, Caller{Kind: CallerDatawatch, Surface: SurfaceDaemon}, CreateInput{
		Kind:    ReqAsk,
		Role:    Role(role),
		Scope:   Scope{Kind: ScopeProject, ID: d.project},
		Key:     key,
		Source:  src,
		Content: RequestContent{Ask: "doer for finding " + f.Kind + ": " + f.Detail},
	})
	if err != nil {
		return "", err
	}
	return v.ID, nil
}
