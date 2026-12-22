package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/capacity"
	"github.com/dmz006/datawatch/internal/compute"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/fingerprint"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/session"
)

// SetCapacity wires the admission ledger exposed at GET /api/capacity.
func (s *Server) SetCapacity(l *capacity.Ledger) { s.capacityLedger = l }

// SetCapacity wires the admission ledger on the HTTP server.
func (s *HTTPServer) SetCapacity(l *capacity.Ledger) {
	if s.api != nil {
		s.api.SetCapacity(l)
	}
}

// CapacityAdmitFn blocks (up to a short, caller-chosen timeout) until an
// interactive session start may proceed on the given backend+model's
// node:/llm: pools, or returns an error (typically capacity.ErrWaitTimeout)
// if it can't. On success it also returns the compute node the lease was
// granted on ("" when the admission names no node), and the session must start
// there. holder is a caller-generated key for this admission attempt;
// on success the caller must, once the real session ID is known, bind it via
// the same ledger (see wireCapacity's admitInteractive closure) so the
// existing Reap() cycle in capacity_wiring.go's syncPools releases it
// automatically once the session ends — no separate release call needed.
type CapacityAdmitFn func(ctx context.Context, backend, model, holder string, priority int) (node string, err error)

// SetCapacityAdmit wires interactive-session capacity gating (handleStartSession).
func (s *Server) SetCapacityAdmit(fn CapacityAdmitFn) { s.capacityAdmit = fn }

// SetCapacityAdmit wires interactive-session capacity gating on the HTTP server.
func (s *HTTPServer) SetCapacityAdmit(fn CapacityAdmitFn) {
	if s.api != nil {
		s.api.SetCapacityAdmit(fn)
	}
}

// CapacityBindFn attaches a real session ID to a previously-admitted
// interactive holder key, so the ledger's Reap() can find and release it
// once the session ends. No-op (never called) when capacity isn't wired.
type CapacityBindFn func(holder, sessionID string)

// SetCapacityBind wires the bind-after-start step for interactive sessions.
func (s *Server) SetCapacityBind(fn CapacityBindFn) { s.capacityBind = fn }

// SetCapacityBind wires the bind-after-start step on the HTTP server.
func (s *HTTPServer) SetCapacityBind(fn CapacityBindFn) {
	if s.api != nil {
		s.api.SetCapacityBind(fn)
	}
}

// CapacityReleaseFn releases a previously-admitted interactive holder that
// never reached a bound session (e.g. mgr.Start itself failed after
// admission succeeded) — the reaper's <10-minute unbound-lease grace period
// would eventually free it anyway, but releasing explicitly on a known
// failure avoids holding a slot open needlessly.
type CapacityReleaseFn func(holder string)

// SetCapacityRelease wires the release-on-start-failure step.
func (s *Server) SetCapacityRelease(fn CapacityReleaseFn) { s.capacityRelease = fn }

// SetCapacityRelease wires the release-on-start-failure step on the HTTP server.
func (s *HTTPServer) SetCapacityRelease(fn CapacityReleaseFn) {
	if s.api != nil {
		s.api.SetCapacityRelease(fn)
	}
}

// InferenceRegistry returns the wired LLM registry (nil when not set).
func (s *HTTPServer) InferenceRegistry() *inference.Registry {
	if s.api == nil {
		return nil
	}
	return s.api.inferenceReg
}

// NodeObservation returns the observer figures a compute node's slot count
// reads, from the node detail the observer serves: each GPU's memory, the VRAM
// of every model the node has loaded (the "ollama_model:" envelopes), and the
// busiest GPU's utilisation. ok is false when the detail could not be read; a
// node whose detail has no GPUs returns ok with an empty GPU list.
func (s *HTTPServer) NodeObservation(name string) (obs compute.NodeObservation, ok bool) {
	if s.api == nil {
		return obs, false
	}
	return s.api.nodeObservation(name)
}

// nodeObservation is the Server-level reader behind NodeObservation. The
// headroom measurement probe reads through it too, so both share one reader.
func (s *Server) nodeObservation(name string) (obs compute.NodeObservation, ok bool) {
	if s.computeReg == nil {
		return obs, false
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/compute/nodes/"+name+"/detail", nil)
	s.serveComputeNodeDetail(rec, req, name)
	if rec.Code != http.StatusOK {
		return obs, false
	}
	var d struct {
		GPU []struct {
			UtilPct       float64 `json:"util_pct"`
			MemUsedBytes  uint64  `json:"mem_used_bytes"`
			MemTotalBytes uint64  `json:"mem_total_bytes"`
		} `json:"gpu"`
		Mem struct {
			UsedBytes  uint64 `json:"used_bytes"`
			TotalBytes uint64 `json:"total_bytes"`
		} `json:"mem"`
		Envelopes []struct {
			ID          string `json:"id"`
			GPUMemBytes uint64 `json:"gpu_mem_bytes"`
			RSSBytes    uint64 `json:"rss_bytes"`
		} `json:"envelopes"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &d) != nil {
		return obs, false
	}
	for _, g := range d.GPU {
		obs.GPUs = append(obs.GPUs, compute.GPUMemory{TotalBytes: g.MemTotalBytes, UsedBytes: g.MemUsedBytes})
		obs.MaxUtilPct = max(obs.MaxUtilPct, g.UtilPct)
	}
	obs.SystemTotalBytes = d.Mem.TotalBytes
	obs.SystemUsedBytes = d.Mem.UsedBytes
	for _, e := range d.Envelopes {
		if !strings.HasPrefix(e.ID, "ollama_model:") {
			continue
		}
		if e.GPUMemBytes > 0 {
			obs.LoadedModelBytes = append(obs.LoadedModelBytes, e.GPUMemBytes)
		}
		if e.RSSBytes > 0 {
			obs.CPUModelBytes = append(obs.CPUModelBytes, e.RSSBytes)
		}
	}
	return obs, true
}

// resolvePoolsForBackend mirrors capacity_wiring.go's keys() closure (which
// lives in cmd/datawatch and isn't reachable from here): the llm:/node:
// pools a task or session on this named backend would actually admit
// against. Named-LLM lookup only — a bare kind string like "claude-code"
// with no matching registry entry correctly resolves to no llm:/node: pool
// (just the implicit "host" pool every backend uses).
func (s *Server) resolvePoolsForBackend(backend string) []string {
	if backend == "" || s.inferenceReg == nil {
		return nil
	}
	l, err := s.inferenceReg.Get(backend)
	if err != nil || l == nil {
		return nil
	}
	pools := []string{"llm:" + l.Name}
	// Every claude-code entry also draws on the account pool, so the entry caps
	// cannot add up past the account's.
	if l.Kind == inference.KindClaudeCode {
		pools = append(pools, "account:claude")
	}
	// Every node of the entry is listed so a card scoped to it finds each
	// node a start may land on; a one-node entry lists its one node as before.
	seen := map[string]bool{}
	for _, n := range l.ComputeNodes {
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		pools = append(pools, "node:"+n)
	}
	return pools
}

// prdRelevantPools returns the set of pool names (always including "host")
// that prdID's own backend, plus any per-story/per-task backend override,
// actually resolves to — so a PRD's capacity card can be scoped to its own
// usage instead of the whole machine's ledger. ok is false when prdID isn't
// found or the autonomous subsystem isn't wired.
func (s *Server) prdRelevantPools(prdID string) (relevant map[string]bool, ok bool) {
	if s.autonomousMgr == nil {
		return nil, false
	}
	raw, found := s.autonomousMgr.GetPRD(prdID)
	if !found {
		return nil, false
	}
	prdMap, isMap := raw.(map[string]any)
	if !isMap {
		return nil, false
	}
	relevant = map[string]bool{"host": true}
	addBackend := func(b string) {
		for _, p := range s.resolvePoolsForBackend(b) {
			relevant[p] = true
		}
	}
	if b, _ := prdMap["backend"].(string); b != "" {
		addBackend(b)
	}
	if stories, ok := prdMap["stories"].([]any); ok {
		for _, sRaw := range stories {
			story, isMap := sRaw.(map[string]any)
			if !isMap {
				continue
			}
			if b, _ := story["backend"].(string); b != "" {
				addBackend(b)
			}
			tasks, ok := story["tasks"].([]any)
			if !ok {
				continue
			}
			for _, tRaw := range tasks {
				task, isMap := tRaw.(map[string]any)
				if !isMap {
					continue
				}
				if b, _ := task["backend"].(string); b != "" {
					addBackend(b)
				}
			}
		}
	}
	return relevant, true
}

// capacityPoolJSON is one pool in the /api/capacity response. queue_depth and
// holder are only set on node:<name> pools; they are pointers so every node
// pool reports them (zero / empty when idle) while other pools keep the
// plain PoolStatus shape. HolderNames is the readable, resolved form of the
// same holders (holders stays a raw id array, unchanged for scripts).
type capacityPoolJSON struct {
	capacity.PoolStatus
	QueueDepth *int    `json:"queue_depth,omitempty"`
	Holder     *string `json:"holder,omitempty"`
	// HolderNames is the parallel readable list of Holders (node pools only,
	// mirroring Holder). Always an array there — empty when idle.
	HolderNames []autonomous.HolderNameView `json:"holder_names,omitempty"`
	// For llm:<name> pools: the effective inflight limit and the rule that
	// produced it ("explicit" | "plan_tier" | "kind") — the same
	// inference.EffectiveMaxInflight the daemon's capacity wiring enforces,
	// so the value shown here IS the value the ledger admits against.
	// Nil on non-LLM pools (omitted from JSON). A present 0 means
	// "unlimited by design" (local/API kinds or an explicit operator 0).
	EffectiveMaxInflight *int    `json:"effective_max_inflight,omitempty"`
	InflightSource       *string `json:"inflight_source,omitempty"`
	// Usage carries the per-node usage figures (loaded models, GPU stats;
	// see the nodeUsage contract in node_usage.go) for node:<name> pools.
	// Nil — and therefore omitted from JSON — on host: and llm: pools.
	Usage *nodeUsage `json:"usage,omitempty"`
	// VerifierLimit and VerifierHeld are the node's verifier pool
	// (node-verify:<name>) limit and held count, alongside the executor
	// pool's own limit and held. Nil — omitted from JSON — when that pool
	// has no limit yet. Node pools only.
	VerifierLimit *int `json:"verifier_limit,omitempty"`
	VerifierHeld  *int `json:"verifier_held,omitempty"`
	// FreeGPUMB, HeadroomOK and HeadroomReason are the node's last-seen
	// verifier headroom figures from the daemon's admission cache (node
	// pools only; omitted when the reader is not wired or the node has not
	// been synced).
	FreeGPUMB      *uint64 `json:"free_gpu_mb,omitempty"`
	HeadroomOK     *bool   `json:"headroom_ok,omitempty"`
	HeadroomReason *string `json:"headroom_reason,omitempty"`
}

// capacityResponse is the /api/capacity body.
type capacityResponse struct {
	Pools   []capacityPoolJSON   `json:"pools"`
	Leases  []capacityLeaseJSON  `json:"leases"`
	Waiting []capacityWaiterJSON `json:"waiting"`
	// Warnings are model-to-node collisions from the live config (see
	// modelNodeWarnings). Omitted when there are none.
	Warnings []inference.ModelNodeConflict `json:"warnings,omitempty"`
	// Backoff lists the live per-backend usage back-off flags that gate
	// autonomous dispatch (BL428 Phase 4). Always an array, empty when none.
	Backoff []capacityBackoffJSON `json:"backoff"`
	// PatternsVersion / PatternsStale mirror the usage back-off status: the
	// rate-limit pattern fingerprint and whether an operator has rechecked it.
	// ClaudeCLIVersion is the cached `claude --version` text mixed into the
	// fingerprint ("unknown" when the tool is absent).
	PatternsVersion  string `json:"patterns_version"`
	PatternsStale    bool   `json:"patterns_stale"`
	ClaudeCLIVersion string `json:"claude_cli_version"`
	// Budgets lists the dollar budget state of every LLM that has a budget.
	// Always an array, empty when none.
	Budgets []autonomous.BudgetStatus `json:"budgets"`
	// Tasks lists, for every queued task, the reason it is waiting, and for
	// every running task what it holds. Both are always arrays.
	Tasks capacityTasksJSON `json:"tasks"`
	// Verifier carries the rolling verifier cost aggregates: queue wait, run
	// time and outcome category counts.
	Verifier autonomous.VerifierStatsView `json:"verifier"`
	// Unmapped lists the subscription backends a start named that resolve to
	// no LLM entry. They are held to one session, never treated as unlimited.
	// Omitted when none.
	Unmapped []CapacityUnmapped `json:"unmapped,omitempty"`
	// SessionCap is the host session cap (session.max_sessions) with the
	// operator allowance and supervisor slots above it; over is set while
	// operator sessions run above the cap.
	SessionCap *session.SessionCapStatus `json:"session_cap,omitempty"`
	// Federation is the cluster view, present when a peer is opted in, in a
	// peer_window or matched.
	Federation *CapacityFederation `json:"federation,omitempty"`
	// PoolSummary covers the pools listed above, so ?prd_id= narrows it too.
	PoolSummary capacityPoolSummary `json:"pool_summary"`
}

type capacityPoolSummary struct {
	FreeSlots int    `json:"free_slots"`
	NextNode  string `json:"next_node"`
}

// freeSlots clamps each pool on its own, so one pool over its limit cannot
// cancel another's free slots.
func freeSlots(pools []capacity.PoolStatus) int {
	free := 0
	for _, p := range pools {
		if p.Name == "host" || strings.HasPrefix(p.Name, "node:") {
			free += max(0, p.Limit-p.Held-p.External-p.Overflow)
		}
	}
	return free
}

// nextWorkerNode asks the ledger the way a worker start does (consumer
// session_spawn, and the node pinned for a one-node entry), so it names only a
// node a worker would be admitted to now.
func (s *Server) nextWorkerNode() string {
	if s.cfg == nil {
		return ""
	}
	backend := s.cfg.Autonomous.ExecutionBackend
	if backend == "" {
		backend = s.cfg.Session.LLMBackend
	}
	req, _ := s.admissionRequest(map[string][]string{"backend": {backend}})
	req.Consumer = "session_spawn"
	d := s.capacityLedger.Check(req)
	if d.Kind != capacity.DecisionAdmit {
		return ""
	}
	if d.Node != "" {
		return d.Node
	}
	var nodes []string
	for _, p := range req.Pools {
		if n, ok := strings.CutPrefix(p, "node:"); ok {
			nodes = append(nodes, n)
		}
	}
	if len(nodes) != 1 {
		return ""
	}
	req.Node = nodes[0]
	if s.capacityLedger.Check(req).Kind != capacity.DecisionAdmit {
		return ""
	}
	return nodes[0]
}

// CapacityUnmapped is one subscription backend with no LLM entry and so no pool
// of its own.
type CapacityUnmapped struct {
	Backend  string    `json:"backend"`
	Model    string    `json:"model,omitempty"`
	Count    int       `json:"count"`
	LastSeen time.Time `json:"last_seen"`
}

// CapacityFederation is the cluster view: this host first, then each federated
// peer that is opted in, named in a peer_window or matched, each shown at its
// own pools and sizes (a peer's local llm: and node: pools are its own and add
// to the federated capacity), with per-host and cluster sums and how the Claude
// account is shared.
type CapacityFederation struct {
	Hosts   []CapacityHost       `json:"hosts"`
	Cluster CapacityCluster      `json:"cluster"`
	Account CapacityAccountShare `json:"account"`
	// PendingSharedAccounts are billing-group matches awaiting the operator's
	// confirmation. They count nothing.
	PendingSharedAccounts []CapacityPendingShare `json:"pending_shared_accounts,omitempty"`
}

// CapacityHost is one host in the cluster view.
type CapacityHost struct {
	Name      string `json:"name"`
	Self      bool   `json:"self,omitempty"`
	Reachable bool   `json:"reachable"`
	// Pools are the pools the host reported, at its own limits.
	Pools []fingerprint.PoolUsage `json:"pools,omitempty"`
	// Sums of the host's llm: and node: pools (limits count only pools that
	// have one; UnlimitedPools counts the rest).
	LLMLimit       int `json:"llm_limit"`
	LLMHeld        int `json:"llm_held"`
	NodeLimit      int `json:"node_limit"`
	NodeHeld       int `json:"node_held"`
	UnlimitedPools int `json:"unlimited_pools,omitempty"`
	// SharedAccount: self | confirmed | opted_in | pending | none.
	SharedAccount string `json:"shared_account"`
	// CountedHeld is how much of this host's holding counts against this
	// daemon's account:claude pool.
	CountedHeld int    `json:"counted_held"`
	Note        string `json:"note,omitempty"`
}

// CapacityCluster sums the hosts.
type CapacityCluster struct {
	LLMLimit       int `json:"llm_limit"`
	LLMHeld        int `json:"llm_held"`
	NodeLimit      int `json:"node_limit"`
	NodeHeld       int `json:"node_held"`
	UnlimitedPools int `json:"unlimited_pools,omitempty"`
}

// CapacityAccountShare is the Claude account as this daemon counts it.
type CapacityAccountShare struct {
	Limit     int `json:"limit"`
	LocalHeld int `json:"local_held"`
	PeerHeld  int `json:"peer_held"`
	Total     int `json:"total"`
}

// CapacityPendingShare is one match awaiting confirmation.
type CapacityPendingShare struct {
	ID         string `json:"id"`
	Peer       string `json:"peer"`
	LocalEntry string `json:"local_entry"`
	PeerEntry  string `json:"peer_entry"`
	Message    string `json:"message"`
}

// SetCapacityFederation wires the cluster view builder: it is given this host's
// pool snapshot and returns the view (nil = no federation to show).
func (s *Server) SetCapacityFederation(fn func(local []capacity.PoolStatus) *CapacityFederation) {
	s.capacityFederation = fn
}

// SetCapacityFederation wires the cluster view builder.
func (s *HTTPServer) SetCapacityFederation(fn func(local []capacity.PoolStatus) *CapacityFederation) {
	if s.api != nil {
		s.api.SetCapacityFederation(fn)
	}
}

// SetCapacityUnmapped wires the report of subscription backends with no pool.
func (s *Server) SetCapacityUnmapped(fn func() []CapacityUnmapped) { s.capacityUnmapped = fn }

// SetCapacityUnmapped wires the report of subscription backends with no pool.
func (s *HTTPServer) SetCapacityUnmapped(fn func() []CapacityUnmapped) {
	if s.api != nil {
		s.api.SetCapacityUnmapped(fn)
	}
}

// capacityTasksJSON is the per-task part of the capacity response.
type capacityTasksJSON struct {
	Waiting []autonomous.TaskWaitView `json:"waiting"`
	Running []autonomous.TaskHoldView `json:"running"`
	// Verifying lists tasks in verification; always an array.
	Verifying []autonomous.TaskVerifyView `json:"verifying"`
}

// taskVerifyingProvider is the optional autonomous-manager capability that
// supplies the tasks in verification.
type taskVerifyingProvider interface {
	TaskVerifyingViews() []autonomous.TaskVerifyView
}

// capacityLeaseJSON is one lease in the capacity response: the raw id
// fields (holder, prd_id, …) untouched, plus holder_name — the resolved
// readable form of that holder. Omitted when no name resolver is wired.
type capacityLeaseJSON struct {
	capacity.Lease
	HolderName autonomous.HolderNameView `json:"holder_name,omitempty"`
}

// capacityWaiterJSON is one waiting request in the capacity response: the
// raw id fields (holder, prd_id, pools, reason) untouched, plus holder_name —
// the resolved readable form of the waiting holder.
type capacityWaiterJSON struct {
	capacity.Waiter
	// Cause is the classified wait cause (rate_ceiling, pool_full, …); omitted
	// when the reason is not a known one. ResetsAt is set when the window of a
	// rate ceiling will free the waiter.
	Cause      autonomous.WaitCause      `json:"cause,omitempty"`
	ResetsAt   *time.Time                `json:"resets_at,omitempty"`
	HolderName autonomous.HolderNameView `json:"holder_name,omitempty"`
}

// capacityBackoffJSON is one active usage back-off flag in the capacity
// response. ResetKnown is false when Until is only the maximum back-off
// applied because the rate-limit message named no reset time. Rung names
// the ladder rung that set the flag (burn guard hold_entry hold) and is
// omitted on rate-limit and operator entries.
type capacityBackoffJSON struct {
	Backend    string    `json:"backend"`
	Until      time.Time `json:"until"`
	Reason     string    `json:"reason"`
	ResetKnown bool      `json:"reset_known"`
	Rung       string    `json:"rung,omitempty"`
	// HeldModels lists the models the flag holds (empty = whole backend);
	// OpenModels names known models of the backend that are not held.
	WholeBackend bool     `json:"whole_backend"`
	HeldModels   []string `json:"held_models"`
	OpenModels   []string `json:"open_models"`
}

// taskVisibilityProvider is the optional autonomous-manager capability that
// supplies the per-task wait and hold views. Kept off AutonomousAPI so test
// fakes don't all need it.
type taskVisibilityProvider interface {
	TaskVisibility() ([]autonomous.TaskWaitView, []autonomous.TaskHoldView)
}

// holderNameProvider is the optional autonomous-manager capability that
// resolves raw holder ids into readable names (autonomous/capacity_titles.go).
// Same optional-interface pattern as taskVisibilityProvider: fakes that
// don't know about names simply leave the holder_name fields out.
type holderNameProvider interface {
	ResolveHolder(holderID string) autonomous.HolderName
}

// readableWaitReasoner is the optional autonomous-manager capability that
// words a wait reason readably with the holders named (autonomous/
// capacity_titles.go). Same optional-interface pattern as
// holderNameProvider: fakes without it get raw-holder-id wording instead.
type readableWaitReasoner interface {
	ReadableWaitSentence(reason string) string
}

// readableWaitSentence returns the readable wording of a wait reason: the
// manager's resolver names the holders when it can, otherwise the holders
// appear with their raw ids. Empty reason stays empty.
func readableWaitSentence(mgr AutonomousAPI, reason string) string {
	if reason == "" {
		return ""
	}
	if r, ok := mgr.(readableWaitReasoner); ok {
		return r.ReadableWaitSentence(reason)
	}
	return autonomous.ReadableWaitText(reason, autonomous.WaitReasonHolders(reason), nil)
}

// holderNames returns the manager's holder-name resolver, or nil when the
// wired manager doesn't provide one.
func (s *Server) holderNames() holderNameProvider {
	if p, ok := s.autonomousMgr.(holderNameProvider); ok {
		return p
	}
	return nil
}

// taskVisibility returns the waiting and running task views (empty, never
// nil, when the autonomous subsystem is not wired or has none). With prdID
// set, only that PRD's tasks.
func (s *Server) taskVisibility(prdID string) capacityTasksJSON {
	out := capacityTasksJSON{Waiting: []autonomous.TaskWaitView{}, Running: []autonomous.TaskHoldView{}, Verifying: []autonomous.TaskVerifyView{}}
	res := s.holderNames()
	if vp, ok := s.autonomousMgr.(taskVerifyingProvider); ok {
		for _, v := range vp.TaskVerifyingViews() {
			if prdID != "" && v.PRDID != prdID {
				continue
			}
			if res != nil && v.Readable == "" {
				n := res.ResolveHolder(v.TaskID)
				v.Readable = n.Readable
				v.ShortID = n.ShortID
			}
			out.Verifying = append(out.Verifying, v)
		}
	}
	p, ok := s.autonomousMgr.(taskVisibilityProvider)
	if !ok {
		return out
	}
	waiting, running := p.TaskVisibility()
	for _, w := range waiting {
		if prdID != "" && w.PRDID != prdID {
			continue
		}
		if res != nil && w.Readable == "" {
			n := res.ResolveHolder(w.TaskID)
			w.Readable = n.Readable
			w.ShortID = n.ShortID
		}
		out.Waiting = append(out.Waiting, w)
	}
	for _, h := range running {
		if prdID != "" && h.PRDID != prdID {
			continue
		}
		if res != nil && h.Readable == "" {
			n := res.ResolveHolder(h.TaskID)
			h.Readable = n.Readable
			h.ShortID = n.ShortID
		}
		out.Running = append(out.Running, h)
	}
	return out
}

// capacityBackoff snapshots the live usage back-off flags for the capacity
// response (empty, never nil, when none are wired or active).
func (s *Server) capacityBackoff() []capacityBackoffJSON {
	out := []capacityBackoffJSON{}
	if s.usageBackoff == nil {
		return out
	}
	for _, e := range s.usageBackoff.Live() {
		// The deadline is shown in the daemon's own zone: the flag may have
		// been set from a reset in another zone, and the surfaces show local time.
		local := e.Until.In(time.Local)
		var known []string
		if s.usageBackoff.KnownModels != nil {
			known = s.usageBackoff.KnownModels(e.Backend)
		}
		h := autonomous.HoldFor(e, known)
		out = append(out, capacityBackoffJSON{Backend: e.Backend, Until: local, Reason: e.Reason, ResetKnown: e.ResetKnown, Rung: e.Rung,
			WholeBackend: h.WholeBackend, HeldModels: h.HeldModels, OpenModels: h.OpenModels})
	}
	return out
}

// handleCapacity serves GET /api/capacity: pools, limits, holders and the
// wait queue. With ?prd_id=, scopes the pool list to that PRD's own backend
// usage (always includes "host") instead of the whole machine's ledger —
// otherwise a PRD's capacity card showed unrelated nodes/LLMs any other
// PRD or task happened to be using. Every registered compute node is
// always included (even with no configured limit and no current activity)
// so real hardware isn't invisible just because nobody capped it.
func (s *Server) handleCapacity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.fedCap(w, r, federation.CapAutonomousRead) {
		return
	}
	warnings := s.modelNodeWarnings()
	// long=1 switches on the never-truncated "full" sentence in the resolved
	// holder names (the web tooltip reads it); short form is the default.
	long := r.URL.Query().Get("long") == "1"
	res := s.holderNames()
	// holderView resolves one raw holder id through the manager's shared
	// snapshot (one store read per batch). Nil when no resolver is wired — the
	// holder_name fields are then simply left out, the raw ids still stand.
	holderView := func(id string) *autonomous.HolderNameView {
		if res == nil || id == "" {
			return nil
		}
		v := res.ResolveHolder(id).View(long)
		return &v
	}
	if s.capacityLedger == nil {
		empty := capacityResponse{Pools: []capacityPoolJSON{}, Leases: []capacityLeaseJSON{}, Waiting: []capacityWaiterJSON{}, Warnings: warnings, Backoff: s.capacityBackoff(), Budgets: s.budgetStatuses(), Tasks: s.taskVisibility(r.URL.Query().Get("prd_id")), Verifier: autonomous.DefaultVerifierStats.Snapshot()}
		empty.PatternsVersion, empty.ClaudeCLIVersion, empty.PatternsStale = s.rateLimitPatternsStatus()
		writeJSONOK(w, empty)
		return
	}
	st := s.capacityLedger.SnapshotWatched(s.capacityWatchdogThreshold, capacity.LogLockWedge)
	if st.Pools == nil {
		st.Pools = []capacity.PoolStatus{}
	}
	if st.Leases == nil {
		st.Leases = []capacity.Lease{}
	}
	if st.Waiting == nil {
		st.Waiting = []capacity.Waiter{}
	}

	// Waiters per pool, counted over the whole ledger before any ?prd_id=
	// scoping so a node's queue_depth is the real pool depth.
	waitersOn := map[string]int{}
	for _, wtr := range st.Waiting {
		for _, p := range wtr.Pools {
			waitersOn[p]++
		}
	}

	have := map[string]bool{}
	for _, p := range st.Pools {
		have[p.Name] = true
	}
	if s.computeReg != nil {
		for _, n := range s.computeReg.List() {
			if !have["node:"+n.Name] {
				st.Pools = append(st.Pools, capacity.PoolStatus{Name: "node:" + n.Name})
				have["node:"+n.Name] = true
			}
		}
	}

	// Prune the per-node usage cache once per request, against the full
	// registered node set and before any ?prd_id= scoping, so scoping to a
	// PRD's own pools never evicts cache entries for other nodes.
	if s.computeReg != nil {
		names := []string{}
		for _, n := range s.computeReg.List() {
			names = append(names, n.Name)
		}
		s.nodeUsageCache().prune(names)
	}

	if prdID := r.URL.Query().Get("prd_id"); prdID != "" {
		relevant, ok := s.prdRelevantPools(prdID)
		if ok {
			filtered := st.Pools[:0]
			for _, p := range st.Pools {
				if relevant[p.Name] {
					filtered = append(filtered, p)
				}
			}
			st.Pools = filtered
		}
		// v8.36.9 — Leases/Waiting used to be returned unfiltered even when
		// scoping by prd_id, so a PRD's own capacity card either showed
		// every other PRD's leases/waits too, or (for entries the ledger
		// never tagged with a PRDID at all — e.g. the verifier's own
		// capacity request before this release) showed nothing for a PRD
		// that genuinely had something waiting. Now that every autonomous
		// capacity request sets PRDID, filter both to this PRD's own.
		leasesFiltered := st.Leases[:0]
		for _, l := range st.Leases {
			if l.PRDID == prdID {
				leasesFiltered = append(leasesFiltered, l)
			}
		}
		st.Leases = leasesFiltered
		waitingFiltered := st.Waiting[:0]
		for _, wtr := range st.Waiting {
			if wtr.PRDID == prdID {
				waitingFiltered = append(waitingFiltered, wtr)
			}
		}
		st.Waiting = waitingFiltered
	}

	sort.Slice(st.Pools, func(i, j int) bool { return st.Pools[i].Name < st.Pools[j].Name })

	leases := make([]capacityLeaseJSON, 0, len(st.Leases))
	for _, l := range st.Leases {
		cj := capacityLeaseJSON{Lease: l}
		if v := holderView(l.Holder); v != nil {
			cj.HolderName = *v
		}
		leases = append(leases, cj)
	}
	waitingJSON := make([]capacityWaiterJSON, 0, len(st.Waiting))
	for _, wtr := range st.Waiting {
		cj := capacityWaiterJSON{Waiter: wtr, Cause: autonomous.ClassifyWaitReason(wtr.Reason)}
		if cj.Cause == autonomous.WaitCauseRateCeiling {
			cj.ResetsAt = rateWaiterResetsAt(wtr.Reason, st.Pools)
		}
		if v := holderView(wtr.Holder); v != nil {
			cj.HolderName = *v
		}
		waitingJSON = append(waitingJSON, cj)
	}

	out := capacityResponse{Pools: make([]capacityPoolJSON, 0, len(st.Pools)), Leases: leases, Waiting: waitingJSON, Warnings: warnings, Backoff: s.capacityBackoff(), Budgets: s.budgetStatuses(), Tasks: s.taskVisibility(r.URL.Query().Get("prd_id")), Verifier: autonomous.DefaultVerifierStats.Snapshot()}
	out.PatternsVersion, out.ClaudeCLIVersion, out.PatternsStale = s.rateLimitPatternsStatus()
	// node-verify pools are gathered once so each node pool can report its
	// verifier limit and held alongside its own limit and held.
	verifierPool := map[string]capacity.PoolStatus{}
	for _, p := range st.Pools {
		if strings.HasPrefix(p.Name, "node-verify:") {
			verifierPool[p.Name] = p
		}
	}
	for _, p := range st.Pools {
		pj := capacityPoolJSON{PoolStatus: p}
		if strings.HasPrefix(p.Name, "node:") {
			depth := waitersOn[p.Name]
			holder := strings.Join(p.Holders, ",")
			pj.QueueDepth = &depth
			pj.Holder = &holder
			if s.computeReg != nil {
				if n, err := s.computeReg.Get(strings.TrimPrefix(p.Name, "node:")); err == nil && n != nil {
					// Non-blocking: the cache returns the cached figure (or a
					// pending placeholder) immediately and starts at most one
					// background refresh per node — it never waits on the
					// network probes, so this handler stays fast.
					u := s.nodeUsageCache().get(s, *n)
					pj.Usage = &u
				}
				// The node's verifier pool limit and held count, next to this
				// executor pool's own limit and held.
				if vp, ok := verifierPool["node-verify:"+strings.TrimPrefix(p.Name, "node:")]; ok {
					verLimit, verHeld := vp.Limit, vp.Held
					pj.VerifierLimit = &verLimit
					pj.VerifierHeld = &verHeld
				}
				// The node's last-seen verifier headroom, from the daemon's
				// admission cache (no observer I/O here).
				if s.verifierNodeStatus != nil {
					if stt, ok := s.verifierNodeStatus(strings.TrimPrefix(p.Name, "node:")); ok {
						freeMB, okVal, reason := stt.FreeMB, stt.HeadroomOK, stt.HeadroomReason
						pj.FreeGPUMB = &freeMB
						pj.HeadroomOK = &okVal
						pj.HeadroomReason = &reason
					}
				}
			}
			// holder_names: the same holders as readable objects, alongside the
			// untouched comma-string and the raw holders array.
			pj.HolderNames = make([]autonomous.HolderNameView, 0, len(p.Holders))
			for _, h := range p.Holders {
				if v := holderView(h); v != nil {
					pj.HolderNames = append(pj.HolderNames, *v)
				}
			}
		}
		if llmName := strings.TrimPrefix(p.Name, "llm:"); strings.HasPrefix(p.Name, "llm:") && s.inferenceReg != nil {
			if l, err := s.inferenceReg.Get(llmName); err == nil && l != nil {
				var table map[string]int
				if s.cfg != nil {
					table = s.cfg.Autonomous.PlanTierMaxInflight
				}
				effective := inference.EffectiveMaxInflight(*l, table)
				source := string(inference.InflightSourceOf(*l, table))
				pj.EffectiveMaxInflight = &effective
				pj.InflightSource = &source
			}
		}
		out.Pools = append(out.Pools, pj)
	}
	out.PoolSummary = capacityPoolSummary{FreeSlots: freeSlots(st.Pools), NextNode: s.nextWorkerNode()}
	if s.capacityUnmapped != nil {
		out.Unmapped = s.capacityUnmapped()
	}
	if s.capacityFederation != nil {
		if fed := s.capacityFederation(st.Pools); fed != nil && len(fed.Hosts) > 1 {
			out.Federation = fed
		}
	}
	if s.manager != nil {
		if sc := s.manager.SessionCap(); sc.Max > 0 {
			out.SessionCap = &sc
		}
	}
	writeJSONOK(w, out)
}

// rateWaiterResetsAt returns when the rate window will free a waiter blocked
// by a rate ceiling: the reset the reason names, else the ceilinged pool's own
// reset from the snapshot. Nil when neither is known.
func rateWaiterResetsAt(reason string, pools []capacity.PoolStatus) *time.Time {
	pool, at, ok := autonomous.RateCeilingWaitFacts(reason)
	if !ok {
		return nil
	}
	if !at.IsZero() {
		return &at
	}
	for _, p := range pools {
		if p.Name == pool && !p.RateResetsAt.IsZero() {
			at := p.RateResetsAt
			return &at
		}
	}
	return nil
}

// capacityRefusalMessage is the operator-facing text for a refused interactive
// start admission. A bare "context deadline exceeded" says nothing, so the
// message names the backend (llm), model, node and the wait timeout that
// applied, followed by the ledger's own reason when it gave one.
func capacityRefusalMessage(err error, llmRef, model, node string, waitSecs int) string {
	or := func(v string) string {
		if v == "" {
			return "(none)"
		}
		return v
	}
	cause := err.Error()
	if errors.Is(err, context.DeadlineExceeded) {
		cause = "interactive start waited " + strconv.Itoa(waitSecs) + "s (session.capacity_wait_seconds) for a free slot and gave up: " + cause
	}
	return "capacity: " + cause + " [llm=" + or(llmRef) + " model=" + or(model) +
		" node=" + or(node) + " wait_timeout=" + strconv.Itoa(waitSecs) + "s]"
}
