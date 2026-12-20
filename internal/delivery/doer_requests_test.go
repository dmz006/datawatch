package delivery

import (
	"context"
	"testing"

	"github.com/dmz006/datawatch/internal/supervisorloop"
)

// Design piece 17: the open check reads the request store's own state, and a closed request lets the next finding of that key make one.
func TestDoerRequestStoreOpensOneRequestPerFindingKey(t *testing.T) {
	ctx := context.Background()
	fx := newReqFx(t, testKey(7))
	store := NewDoerRequestStore(fx.s, "proj")
	f := supervisorloop.DoerFinding{Kind: "stalled", Key: "stalled\x1fauto-a", Detail: "no progress"}

	first, err := supervisorloop.RequestDoer(ctx, store, nil, f)
	if err != nil || !first.WouldStart {
		t.Fatalf("first: %+v %v", first, err)
	}
	reqs := fx.s.Requests(RequestFilter{Role: RoleDoer})
	if len(reqs) != 1 || reqs[0].Scope != projScope {
		t.Fatalf("requests to doer = %+v, want one in the project scope", reqs)
	}
	if again, err := supervisorloop.RequestDoer(ctx, store, nil, f); err != nil || again.WouldStart {
		t.Fatalf("same key while open: %+v %v, want no request", again, err)
	}
	other := supervisorloop.DoerFinding{Kind: "stalled", Key: "stalled\x1fauto-b", Detail: "no progress"}
	if d, err := supervisorloop.RequestDoer(ctx, store, nil, other); err != nil || !d.WouldStart {
		t.Fatalf("other key: %+v %v, want a request", d, err)
	}

	if _, err := fx.s.Change(first.RequestID, func(r *Request) error { r.State = StateDone; return nil }); err != nil {
		t.Fatal(err)
	}
	if d, err := supervisorloop.RequestDoer(ctx, store, nil, f); err != nil || d.WouldStart {
		t.Fatalf("closed but still reported: %+v %v, want no request", d, err)
	}
	if err := supervisorloop.ReleaseDoer(ctx, store, f.Key); err != nil {
		t.Fatal(err)
	}
	if d, err := supervisorloop.RequestDoer(ctx, store, nil, f); err != nil || !d.WouldStart || d.RequestID == first.RequestID {
		t.Fatalf("after release: %+v %v, want a new request", d, err)
	}
	if n := len(fx.s.Requests(RequestFilter{Role: RoleDoer})); n != 3 {
		t.Fatalf("doer requests = %d, want 3", n)
	}
}
