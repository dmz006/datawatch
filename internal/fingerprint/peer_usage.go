package fingerprint

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/server/multiserver"
)

const (
	defaultPeerUsageTTL     = 10 * time.Second
	defaultPeerUsageTimeout = 3 * time.Second
)

// peerUsageEntry is one peer's last good /api/capacity answer: every
// pool's held count and when it was fetched.
type peerUsageEntry struct {
	held    map[string]int
	pools   []PoolUsage
	fetched time.Time
	// waiting is the peer's waiting list from the same good read; known is
	// false when the reply's waiting list was missing or malformed.
	waiting      []PeerWaiter
	waitingKnown bool
}

// PeerUsageCache keeps the last known held counts of federated peers so
// the admission path reads them from memory. Fetching happens only in
// Refresh, RefreshAll and the background goroutine started by Request;
// the cache mutex is never held across a network call.
type PeerUsageCache struct {
	Peers  func() []PeerRef
	Client *http.Client  // optional shared override for every peer (test seam); nil = per-peer clients
	TTL    time.Duration // zero = 10 seconds
	MaxAge time.Duration // zero = 5 times TTL; older entries count as missing
	Now    func() time.Time

	mu          sync.Mutex
	entries     map[string]peerUsageEntry
	inflight    map[string]bool
	unreachable map[string]bool // peers currently in a failure episode
	clients     map[string]usageClient
}

type usageClient struct {
	skipVerify bool
	pin        string
	client     *http.Client
}

func (c *PeerUsageCache) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *PeerUsageCache) ttl() time.Duration {
	if c.TTL > 0 {
		return c.TTL
	}
	return defaultPeerUsageTTL
}

func (c *PeerUsageCache) maxAge() time.Duration {
	if c.MaxAge > 0 {
		return c.MaxAge
	}
	return 5 * c.ttl()
}

// clientFor returns the client for peer's fetch. An injected Client wins
// (the shared test seam); otherwise one client per peer is built from the
// entry's tls_skip_verify and pinned certificate fingerprint through the
// same shared builder as every other peer call, and reused until either
// setting changes.
func (c *PeerUsageCache) clientFor(peer PeerRef) *http.Client {
	if c.Client != nil {
		return c.Client
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if cc, ok := c.clients[peer.Name]; ok && cc.skipVerify == peer.TLSSkipVerify && cc.pin == peer.TLSCertFingerprint {
		return cc.client
	}
	if c.clients == nil {
		c.clients = map[string]usageClient{}
	}
	cl := multiserver.PeerHTTPClient(peer.TLSSkipVerify, peer.TLSCertFingerprint, defaultPeerUsageTimeout)
	c.clients[peer.Name] = usageClient{skipVerify: peer.TLSSkipVerify, pin: peer.TLSCertFingerprint, client: cl}
	return cl
}

// Held returns the cached held count of pool on peer. It is a pure
// in-memory read: a missing or too-old entry, or a pool the peer did not
// report, gives (0, false). It never does I/O.
func (c *PeerUsageCache) Held(peer, pool string) (int, bool) {
	c.mu.Lock()
	e, ok := c.entries[peer]
	c.mu.Unlock()
	if !ok || c.now().Sub(e.fetched) > c.maxAge() {
		return 0, false
	}
	n, ok := e.held[pool]
	return n, ok
}

// Pools returns the pools peer last reported, each at that peer's own limit
// and held count, in the order the peer listed them. A missing or too-old entry
// gives (nil, false). It never does I/O.
func (c *PeerUsageCache) Pools(peer string) ([]PoolUsage, bool) {
	c.mu.Lock()
	e, ok := c.entries[peer]
	c.mu.Unlock()
	if !ok || c.now().Sub(e.fetched) > c.maxAge() {
		return nil, false
	}
	return append([]PoolUsage(nil), e.pools...), true
}

// PeerWaiter is one request a peer's capacity ledger reports as waiting. The
// text is another computer's data: it is stored and returned, never run or logged.
type PeerWaiter struct {
	Holder   string    `json:"holder"`
	PRDID    string    `json:"prd_id"`
	Pools    []string  `json:"pools"`
	Priority int       `json:"priority"`
	Since    time.Time `json:"since"`
	Reason   string    `json:"reason"`
	Cause    string    `json:"cause"`
	Nodes    []string  `json:"nodes"`
}

// PeerWaitingView is what a peer's last good read said about its waiting list.
type PeerWaitingView struct {
	ReadAt  time.Time    // when that good read was made
	Fresh   bool         // ReadAt is within the same age rule Pools uses
	Known   bool         // the peer sent a well-formed waiting list; false = not known
	Waiting []PeerWaiter // a copy owned by the caller; nil when not Known
}

// Waiting returns peer's waiting list from its last good read. It is a pure
// in-memory read and still answers, marked not Fresh, after the data is too
// old. A peer never read successfully gives (zero, false).
func (c *PeerUsageCache) Waiting(peer string) (PeerWaitingView, bool) {
	c.mu.Lock()
	e, ok := c.entries[peer]
	c.mu.Unlock()
	if !ok {
		return PeerWaitingView{}, false
	}
	v := PeerWaitingView{
		ReadAt: e.fetched,
		Fresh:  c.now().Sub(e.fetched) <= c.maxAge(),
		Known:  e.waitingKnown,
	}
	if e.waitingKnown {
		v.Waiting = copyPeerWaiters(e.waiting)
	}
	return v, true
}

// stale reports whether peer has no entry or one older than the TTL.
func (c *PeerUsageCache) stale(peer string) bool {
	c.mu.Lock()
	e, ok := c.entries[peer]
	c.mu.Unlock()
	return !ok || c.now().Sub(e.fetched) > c.ttl()
}

// claim marks peer as having a fetch in flight; false means one already is.
func (c *PeerUsageCache) claim(peer string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inflight[peer] {
		return false
	}
	if c.inflight == nil {
		c.inflight = make(map[string]bool)
	}
	c.inflight[peer] = true
	return true
}

func (c *PeerUsageCache) release(peer string) {
	c.mu.Lock()
	delete(c.inflight, peer)
	c.mu.Unlock()
}

// Refresh fetches peer's /api/capacity and stores every pool's held
// count. If a fetch for the same peer is already running it returns nil
// at once without a request. A failure is returned and logged once per
// episode; the previous entry is kept and simply ages out.
func (c *PeerUsageCache) Refresh(ctx context.Context, peer PeerRef) error {
	if !c.claim(peer.Name) {
		return nil
	}
	return c.fetch(ctx, peer)
}

// fetch runs a claimed fetch and releases the claim.
func (c *PeerUsageCache) fetch(ctx context.Context, peer PeerRef) error {
	defer c.release(peer.Name)
	entry, err := c.get(ctx, peer)
	if err != nil {
		c.failOnce(peer.Name, err)
		return err
	}
	entry.fetched = c.now()
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]peerUsageEntry)
	}
	c.entries[peer.Name] = entry
	delete(c.unreachable, peer.Name)
	c.mu.Unlock()
	return nil
}

// get performs the HTTP request and parses the pools and the waiting list.
// Only a malformed top-level body fails the read; a bad waiting list is kept
// as not known and never stops the pools from being stored.
func (c *PeerUsageCache) get(ctx context.Context, peer PeerRef) (peerUsageEntry, error) {
	url := strings.TrimSuffix(peer.URL, "/") + "/api/capacity"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return peerUsageEntry{}, err
	}
	if peer.Token != "" {
		req.Header.Set("Authorization", "Bearer "+peer.Token)
	}
	resp, err := c.clientFor(peer).Do(req)
	if err != nil {
		return peerUsageEntry{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return peerUsageEntry{}, fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return peerUsageEntry{}, err
	}
	var view struct {
		Pools   []capacityPoolView `json:"pools"`
		Waiting json.RawMessage    `json:"waiting"`
	}
	if err := json.Unmarshal(body, &view); err != nil {
		return peerUsageEntry{}, err
	}
	held := make(map[string]int, len(view.Pools))
	pools := make([]PoolUsage, 0, len(view.Pools))
	for _, p := range view.Pools {
		held[p.Name] = p.Held
		pools = append(pools, PoolUsage{Name: p.Name, Limit: p.Limit, Held: p.Held, External: p.External, Over: p.Over})
	}
	waiting, known := parsePeerWaiting(view.Waiting)
	return peerUsageEntry{held: held, pools: pools, waiting: waiting, waitingKnown: known}, nil
}

// parsePeerWaiting decodes a raw waiting list. A missing key, null, a value
// that is not a list, a list holding anything but objects, or an entry with a
// wrong-typed field gives (nil, false): not known. An empty list gives
// (empty, true). Nothing here is logged or run.
func parsePeerWaiting(raw json.RawMessage) ([]PeerWaiter, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, false
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, false
	}
	out := make([]PeerWaiter, 0, len(items))
	for _, item := range items {
		it := bytes.TrimSpace(item)
		if len(it) == 0 || it[0] != '{' {
			return nil, false
		}
		var w PeerWaiter
		if err := json.Unmarshal(it, &w); err != nil {
			return nil, false
		}
		out = append(out, w)
	}
	return out, true
}

// copyPeerWaiters returns a deep copy, so a caller cannot change the cache.
func copyPeerWaiters(src []PeerWaiter) []PeerWaiter {
	out := make([]PeerWaiter, len(src))
	for i, w := range src {
		w.Pools = append([]string(nil), w.Pools...)
		w.Nodes = append([]string(nil), w.Nodes...)
		out[i] = w
	}
	return out
}

// RefreshAll refreshes every opted-in peer; peers not opted in get no call.
func (c *PeerUsageCache) RefreshAll(ctx context.Context) {
	if c.Peers == nil {
		return
	}
	for _, p := range c.Peers() {
		if p.OptedIn {
			_ = c.Refresh(ctx, p)
		}
	}
}

// Request is the on-demand hook: when peer's entry is older than the TTL
// (or missing) and no fetch is in flight, it starts one background fetch
// with a bounded context and returns immediately.
func (c *PeerUsageCache) Request(peer PeerRef) {
	if !peer.OptedIn || !c.stale(peer.Name) || !c.claim(peer.Name) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*defaultPeerUsageTimeout)
		defer cancel()
		_ = c.fetch(ctx, peer)
	}()
}

// failOnce marks peer as being in a failure episode and logs it the
// first time the episode is seen; repeated failures of the same peer stay
// silent until the peer answers successfully again.
func (c *PeerUsageCache) failOnce(peer string, why error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.unreachable == nil {
		c.unreachable = make(map[string]bool)
	}
	if c.unreachable[peer] {
		return
	}
	c.unreachable[peer] = true
	log.Printf("[fingerprint] peer %s shared-pool check failed (%v); failing open, silencing until it answers again", peer, why)
}
