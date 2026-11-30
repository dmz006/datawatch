// BL6 — per-backend cost rates + summary helpers.
//
// Rates are USD per 1K tokens. Default values reflect the public
// price card for each backend at the time of writing — operators
// override via session.cost_rates in config when their plan differs.
//
// EstimateCost returns the dollar estimate for a given (in, out)
// token count. SummaryFor aggregates a slice of sessions into total
// tokens + dollars. Both are pure helpers; the manager populates the
// per-session counters.

package session

import (
	"errors"
	"strings"
	"time"
)

// ErrSessionNotFound is returned by helpers that require an existing
// session but the supplied ID didn't match.
var ErrSessionNotFound = errors.New("session not found")

// CostRate holds USD per 1K input/output tokens for one backend.
type CostRate struct {
	InPerK  float64 `json:"in_per_k"`
	OutPerK float64 `json:"out_per_k"`
}

// DefaultCostRates returns the built-in rate table. Operators can
// override per-backend via SetCostRates.
func DefaultCostRates() map[string]CostRate {
	return map[string]CostRate{
		"claude-code":     {InPerK: 0.003, OutPerK: 0.015}, // sonnet 4.x ballpark
		"opencode":        {InPerK: 0.003, OutPerK: 0.015},
		"opencode-acp":    {InPerK: 0.003, OutPerK: 0.015},
		"opencode-prompt": {InPerK: 0.003, OutPerK: 0.015},
		"aider":           {InPerK: 0.003, OutPerK: 0.015},
		"goose":           {InPerK: 0.003, OutPerK: 0.015},
		"gemini":          {InPerK: 0.0035, OutPerK: 0.0105}, // gemini 1.5 pro ballpark
		"openwebui":       {InPerK: 0, OutPerK: 0},           // self-hosted by default
		"ollama":          {InPerK: 0, OutPerK: 0},           // local
		"shell":           {InPerK: 0, OutPerK: 0},
	}
}

// EstimateCost returns the USD cost of (tokensIn, tokensOut) at the
// given rate.
func EstimateCost(rate CostRate, tokensIn, tokensOut int) float64 {
	return float64(tokensIn)/1000*rate.InPerK +
		float64(tokensOut)/1000*rate.OutPerK
}

// CostSummary aggregates one or many sessions for reporting.
type CostSummary struct {
	Sessions int     `json:"sessions"`
	TotalIn  int     `json:"total_tokens_in"`
	TotalOut int     `json:"total_tokens_out"`
	TotalUSD float64 `json:"total_usd"`
	// SubagentIn and SubagentOut are the part of TotalIn and TotalOut that
	// came from subagents of the listed sessions.
	SubagentIn  int                   `json:"subagent_tokens_in,omitempty"`
	SubagentOut int                   `json:"subagent_tokens_out,omitempty"`
	PerBackend  map[string]CostBucket `json:"per_backend,omitempty"`
}

// CostBucket is the per-backend breakdown.
type CostBucket struct {
	Sessions  int     `json:"sessions"`
	TokensIn  int     `json:"tokens_in"`
	TokensOut int     `json:"tokens_out"`
	USD       float64 `json:"usd"`
}

// SummaryFor rolls a slice of sessions into one CostSummary.
func SummaryFor(sessions []*Session) CostSummary {
	out := CostSummary{PerBackend: map[string]CostBucket{}}
	for _, s := range sessions {
		out.Sessions++
		out.TotalIn += s.TokensIn
		out.TotalOut += s.TokensOut
		out.TotalUSD += s.EstCostUSD
		out.SubagentIn += s.SubagentTokensIn
		out.SubagentOut += s.SubagentTokensOut
		b := out.PerBackend[s.BackendFamily]
		b.Sessions++
		b.TokensIn += s.TokensIn
		b.TokensOut += s.TokensOut
		b.USD += s.EstCostUSD
		out.PerBackend[s.BackendFamily] = b
	}
	return out
}

// AddUsage updates a session's running token + cost counters using
// the rate for sess.BackendFamily (or override if non-empty).
func (m *Manager) AddUsage(sessID string, tokensIn, tokensOut int, override CostRate) error {
	return m.addUsage(sessID, tokensIn, tokensOut, override, nil)
}

// AddUsageLinesRead is AddUsage plus persisting the usage-tracker's new
// "lines already counted" checkpoint in the same save, so a daemon
// restart resumes from here instead of re-counting from line 0 (see
// Session.UsageLinesRead's doc comment in store.go). Used by
// claude-code and aider.
func (m *Manager) AddUsageLinesRead(sessID string, tokensIn, tokensOut, linesRead int) error {
	return m.addUsage(sessID, tokensIn, tokensOut, CostRate{}, func(sess *Session) {
		sess.UsageLinesRead = linesRead
	})
}

// AddClaudeUsage is AddUsageLinesRead plus the cache and tool-call totals the
// claude-code transcript reader returns. TokensIn stays the non-cache input;
// the extra values only feed the session record and the spend ledger.
func (m *Manager) AddClaudeUsage(sessID string, d ClaudeUsageDelta) error {
	return m.addUsage(sessID, d.In, d.Out, CostRate{}, func(sess *Session) {
		sess.UsageLinesRead = d.LinesRead
		sess.CacheReadTokens += d.CacheRead
		sess.CacheCreationTokens += d.CacheCreation
		sess.ToolCalls += d.ToolCalls
		sess.ToolSeconds += d.ToolSeconds
	})
}

// AddUsageLastTotals is AddUsage plus persisting the usage-tracker's new
// "last cumulative total seen" checkpoint in the same save, so a daemon
// restart resumes the delta from here instead of diffing against zero
// (see Session.UsageLastIn/UsageLastOut's doc comment in store.go).
// Used by opencode and goose, whose own export commands report a
// lifetime-cumulative total rather than a per-tick delta.
func (m *Manager) AddUsageLastTotals(sessID string, tokensIn, tokensOut, curIn, curOut int) error {
	return m.addUsage(sessID, tokensIn, tokensOut, CostRate{}, func(sess *Session) {
		sess.UsageLastIn = curIn
		sess.UsageLastOut = curOut
	})
}

// resetPreFixUsageIfCorrupted discards sess's stored TokensIn/TokensOut/
// EstCostUSD when they can only have come from the pre-v9.0.8 tracker
// bug: real usage was reported at some point (TokensIn or TokensOut is
// non-zero) but no checkpoint was ever persisted (UsageLinesRead and
// UsageLastIn/Out are all still zero) -- impossible for a session whose
// tracker ran under the fixed code, which always persists a checkpoint
// on its very first tick. A session with no usage ever reported, or one
// already carrying a real checkpoint, is left untouched. Scoped to
// currently-active sessions only (called right before their tracker
// goroutine (re)starts) -- a terminal/historical session never reaches
// this code path again, so its stored totals (if any are wrong) are
// left as a known, documented limitation rather than guessed at.
func (m *Manager) resetPreFixUsageIfCorrupted(sess *Session) {
	if sess.UsageLinesRead != 0 || sess.UsageLastIn != 0 || sess.UsageLastOut != 0 {
		return
	}
	if sess.TokensIn == 0 && sess.TokensOut == 0 {
		return
	}
	sess.TokensIn = 0
	sess.TokensOut = 0
	sess.EstCostUSD = 0
	_ = m.SaveSession(sess)
}

func (m *Manager) addUsage(sessID string, tokensIn, tokensOut int, override CostRate, setTracker func(*Session)) error {
	sess, ok := m.GetSession(sessID)
	if !ok {
		// fall back to short-id resolver
		if alt, ok2 := m.GetSession(sessID); ok2 {
			sess = alt
		} else {
			return ErrSessionNotFound
		}
	}
	rate := override
	if rate.InPerK == 0 && rate.OutPerK == 0 {
		if r, ok := m.costRate(sess.BackendFamily); ok {
			rate = r
		}
	}
	deltaUSD := EstimateCost(rate, tokensIn, tokensOut)
	// The session pointer is shared with readers that copy it under the store
	// lock. setTracker only sets fields: it must not call the store.
	m.store.writeFields(func() {
		sess.TokensIn += tokensIn
		sess.TokensOut += tokensOut
		sess.EstCostUSD += deltaUSD
		if setTracker != nil {
			setTracker(sess)
		}
	})
	if err := m.SaveSession(sess); err != nil {
		return err
	}
	m.upsertLedger(sess)
	if tokensIn != 0 || tokensOut != 0 {
		m.emitUsageEvent(UsageEvent{
			SessionID: sess.FullID,
			Backend:   sess.BackendFamily,
			At:        time.Now(),
			TokensIn:  tokensIn,
			TokensOut: tokensOut,
			USD:       deltaUSD,
		})
	}
	return nil
}

// UsageEvent is one usage delta (not a cumulative total) priced at the
// configured session.cost_rates. Backend is the session backend name, the
// same name the capacity admission passes to the inference registry to build
// its llm:<name> pool.
type UsageEvent struct {
	SessionID string
	Backend   string
	At        time.Time
	TokensIn  int
	TokensOut int
	USD       float64
}

// SetUsageEventHook registers fn to be called after each saved usage delta.
// A nil fn clears the hook. The hook runs on the caller's goroutine without
// any manager lock held.
func (m *Manager) SetUsageEventHook(fn func(UsageEvent)) {
	m.usageHookMu.Lock()
	m.usageHook = fn
	m.usageHookMu.Unlock()
}

func (m *Manager) emitUsageEvent(ev UsageEvent) {
	m.usageHookMu.RLock()
	fn := m.usageHook
	m.usageHookMu.RUnlock()
	if fn != nil {
		fn(ev)
	}
}

// CostRateFor returns the manager's effective rate for backend, the same
// lookup AddUsage prices usage with (a rate for an exact backend name, else
// the family fallback, else absent). Exposed so read-only surfaces — e.g. the
// cost_report MCP tool — can price with the daemon's own table instead of
// keeping a second copy of it.
func (m *Manager) CostRateFor(backend string) (CostRate, bool) {
	return m.costRate(backend)
}

// costRate returns the rate for backend, falling back to the matching
// family (e.g. "opencode-acp" → "opencode") and finally the empty rate.
func (m *Manager) costRate(backend string) (CostRate, bool) {
	if m.costRates == nil {
		m.costRates = DefaultCostRates()
	}
	if r, ok := m.costRates[backend]; ok {
		return r, true
	}
	if idx := strings.IndexByte(backend, '-'); idx > 0 {
		if r, ok := m.costRates[backend[:idx]]; ok {
			return r, true
		}
	}
	return CostRate{}, false
}

// SetCostRates replaces the rate table (operator config).
func (m *Manager) SetCostRates(rates map[string]CostRate) {
	if rates == nil {
		m.costRates = DefaultCostRates()
		return
	}
	m.costRates = rates
}
