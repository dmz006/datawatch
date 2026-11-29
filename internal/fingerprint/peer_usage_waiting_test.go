package fingerprint

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

// serveCapacityBody answers /api/capacity with body verbatim after the same
// bearer check serveCapacity makes.
func serveCapacityBody(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			http.Error(w, "missing bearer token", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
}

const waitingTestPools = `"pools":[{"name":"node:peer-node","held":3,"limit":4}]`

const waitingTestGood = `[{"holder":"prd-a/story-1","prd_id":"prd-a","pools":["node:peer-node"],` +
	`"priority":5,"since":"2026-11-29T10:00:00Z","reason":"pool full","cause":"pool_full","nodes":["peer-node"]}]`

func TestPeerUsageKeepsWaitingAndReadTime(t *testing.T) {
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "boom", http.StatusServiceUnavailable)
			return
		}
		serveCapacityBody(`{`+waitingTestPools+`,"waiting":`+waitingTestGood+`}`)(w, r)
	}))
	defer srv.Close()
	peer := PeerRef{Name: "peer-a", URL: srv.URL, Token: "tok", OptedIn: true}
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	c := &PeerUsageCache{TTL: 10 * time.Second, MaxAge: 50 * time.Second, Now: func() time.Time { return now }}
	if err := c.Refresh(context.Background(), peer); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	readAt := now

	v, ok := c.Waiting("peer-a")
	if !ok || !v.Known || !v.Fresh || !v.ReadAt.Equal(readAt) || len(v.Waiting) != 1 {
		t.Fatalf("fresh good read: got %+v ok=%v, want known, fresh, read time %v, one waiter", v, ok, readAt)
	}
	want := PeerWaiter{
		Holder: "prd-a/story-1", PRDID: "prd-a", Pools: []string{"node:peer-node"}, Priority: 5,
		Since: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC), Reason: "pool full",
		Cause: "pool_full", Nodes: []string{"peer-node"},
	}
	if !reflect.DeepEqual(v.Waiting[0], want) {
		t.Fatalf("waiter = %+v, want %+v", v.Waiting[0], want)
	}

	// Too old: still answered, marked not fresh, list and read time kept.
	now = readAt.Add(51 * time.Second)
	old, ok := c.Waiting("peer-a")
	if !ok || old.Fresh || !old.Known || !old.ReadAt.Equal(readAt) || !reflect.DeepEqual(old.Waiting, v.Waiting) {
		t.Fatalf("too-old read: got %+v ok=%v, want answered, not fresh, same list and read time", old, ok)
	}
	if _, ok := c.Pools("peer-a"); ok {
		t.Fatalf("Pools after maxAge: ok=true, want false (unchanged behaviour)")
	}

	// A later failed read changes neither the list nor the read time.
	fail.Store(true)
	now = readAt.Add(60 * time.Second)
	if err := c.Refresh(context.Background(), peer); err == nil {
		t.Fatalf("Refresh against failing peer: want error")
	}
	after, ok := c.Waiting("peer-a")
	if !ok || !after.ReadAt.Equal(readAt) || after.Fresh || !after.Known || !reflect.DeepEqual(after.Waiting, v.Waiting) {
		t.Fatalf("after failed read: got %+v ok=%v, want the earlier list and read time unchanged", after, ok)
	}
}

func TestPeerUsageWaitingMalformedIsNotKnown(t *testing.T) {
	cases := []struct {
		name    string
		waiting string // "" = the key is missing from the reply
	}{
		{"missing", ""},
		{"null", `null`},
		{"string", `"x"`},
		{"object", `{}`},
		{"non-entry", `[1]`},
		{"null entry", `[null]`},
		{"wrong field type", `[{"holder":5}]`},
		{"wrong time type", `[{"since":"yesterday"}]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{` + waitingTestPools
			if tc.waiting != "" {
				body += `,"waiting":` + tc.waiting
			}
			body += `}`
			srv := httptest.NewServer(serveCapacityBody(body))
			defer srv.Close()
			peer := PeerRef{Name: "peer-a", URL: srv.URL, Token: "tok", OptedIn: true}
			c := &PeerUsageCache{Now: func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) }}
			if err := c.Refresh(context.Background(), peer); err != nil {
				t.Fatalf("Refresh: a bad waiting list must not fail the read: %v", err)
			}
			v, ok := c.Waiting("peer-a")
			if !ok {
				t.Fatalf("Waiting: ok=false after a good read, want an answer")
			}
			if v.Known || v.Waiting != nil {
				t.Fatalf("Waiting = known %v, list %+v; want not known and nil", v.Known, v.Waiting)
			}
			if n, ok := c.Held("peer-a", "node:peer-node"); !ok || n != 3 {
				t.Fatalf("Held = %d,%v want 3,true: pools must still be stored", n, ok)
			}
			pools, ok := c.Pools("peer-a")
			if !ok || len(pools) != 1 || pools[0].Name != "node:peer-node" || pools[0].Limit != 4 || pools[0].Held != 3 {
				t.Fatalf("Pools = %+v,%v; want the reported pool", pools, ok)
			}
		})
	}
}

func TestPeerUsageEmptyWaitingIsKnownAndEmpty(t *testing.T) {
	srv := httptest.NewServer(serveCapacityBody(`{` + waitingTestPools + `,"waiting":[]}`))
	defer srv.Close()
	peer := PeerRef{Name: "peer-a", URL: srv.URL, Token: "tok", OptedIn: true}
	c := &PeerUsageCache{Now: func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) }}
	if err := c.Refresh(context.Background(), peer); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	v, ok := c.Waiting("peer-a")
	if !ok || !v.Known || len(v.Waiting) != 0 {
		t.Fatalf("empty list: got %+v ok=%v, want known and empty", v, ok)
	}
}

func TestPeerUsageWaitingReturnsCopy(t *testing.T) {
	srv := httptest.NewServer(serveCapacityBody(`{` + waitingTestPools + `,"waiting":` + waitingTestGood + `}`))
	defer srv.Close()
	peer := PeerRef{Name: "peer-a", URL: srv.URL, Token: "tok", OptedIn: true}
	c := &PeerUsageCache{Now: func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) }}
	if err := c.Refresh(context.Background(), peer); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	v, ok := c.Waiting("peer-a")
	if !ok || len(v.Waiting) != 1 {
		t.Fatalf("Waiting = %+v ok=%v, want one waiter", v.Waiting, ok)
	}
	v.Waiting[0].Pools[0] = "changed"
	v.Waiting[0].Nodes[0] = "changed"
	v.Waiting[0].Holder = "changed"
	again, ok := c.Waiting("peer-a")
	if !ok || again.Waiting[0].Pools[0] != "node:peer-node" || again.Waiting[0].Nodes[0] != "peer-node" || again.Waiting[0].Holder != "prd-a/story-1" {
		t.Fatalf("caller edit reached the cache: %+v", again.Waiting)
	}
}

func TestPeerUsageWaitingFreshUsesMaxAgeNotTTL(t *testing.T) {
	srv := httptest.NewServer(serveCapacityBody(`{` + waitingTestPools + `,"waiting":` + waitingTestGood + `}`))
	defer srv.Close()
	peer := PeerRef{Name: "peer-a", URL: srv.URL, Token: "tok", OptedIn: true}
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	c := &PeerUsageCache{TTL: 10 * time.Second, MaxAge: 50 * time.Second, Now: func() time.Time { return now }}
	if err := c.Refresh(context.Background(), peer); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	readAt := now

	// Past the TTL but within MaxAge: the list is still fresh, as Pools is still served.
	now = readAt.Add(30 * time.Second)
	if v, ok := c.Waiting("peer-a"); !ok || !v.Fresh {
		t.Fatalf("30s after read (TTL 10s, MaxAge 50s): got %+v ok=%v, want fresh", v, ok)
	}

	// Exact MaxAge boundary: fresh and served by Pools; one nanosecond later neither is.
	now = readAt.Add(50 * time.Second)
	atMax, ok := c.Waiting("peer-a")
	_, poolsOK := c.Pools("peer-a")
	if !ok || !atMax.Fresh || !poolsOK {
		t.Fatalf("at MaxAge: Waiting fresh=%v, Pools ok=%v; want both true", atMax.Fresh, poolsOK)
	}
	now = readAt.Add(50*time.Second + time.Nanosecond)
	past, ok := c.Waiting("peer-a")
	_, poolsOK = c.Pools("peer-a")
	if !ok || past.Fresh || poolsOK {
		t.Fatalf("past MaxAge: Waiting fresh=%v, Pools ok=%v; want both false", past.Fresh, poolsOK)
	}
}

func TestPeerUsageBadWaitingAfterGoodGivesNotKnown(t *testing.T) {
	var body atomic.Value
	body.Store(`{` + waitingTestPools + `,"waiting":` + waitingTestGood + `}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveCapacityBody(body.Load().(string))(w, r)
	}))
	defer srv.Close()
	peer := PeerRef{Name: "peer-a", URL: srv.URL, Token: "tok", OptedIn: true}
	c := &PeerUsageCache{Now: func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) }}
	if err := c.Refresh(context.Background(), peer); err != nil {
		t.Fatalf("good Refresh: %v", err)
	}
	if v, ok := c.Waiting("peer-a"); !ok || !v.Known || len(v.Waiting) != 1 {
		t.Fatalf("after good read: got %+v ok=%v, want known with one waiter", v, ok)
	}

	// A later read with a malformed waiting value: the old list must not survive.
	body.Store(`{` + waitingTestPools + `,"waiting":null}`)
	if err := c.Refresh(context.Background(), peer); err != nil {
		t.Fatalf("bad-waiting Refresh: %v", err)
	}
	v, ok := c.Waiting("peer-a")
	if !ok || v.Known || v.Waiting != nil {
		t.Fatalf("after bad waiting: got known %v, list %+v ok=%v; want not known and nil", v.Known, v.Waiting, ok)
	}
}
