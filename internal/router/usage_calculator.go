// The comm-channel surface of the account usage calculator (the comm-channel
// section of docs/plans/2026-10-23-usage-calculator-design.md; decisions in
// docs/plans/2026-10-25-usage-calculator-decisions.md).
//
// The handler proxies this daemon's REST loopback, the same way the budget,
// cost and stale handlers do (sx2_parity.go), so the reply shows the exact
// data the other surfaces show:
//
//	usage
//	usage advice [variant=V] [policy=P] [lanes=N]
//	usage reading <percent> [lanes=N] [session=N]
//	usage extra <points>
//	usage work <points|clear>
//
// lanes=N on the advice is the what-if lane count (not saved). A reading
// still parses lanes=N for older callers but never sends it: the daemon
// stamps each reading with the Claude lanes running in the ledger.
//
// The advice is rendered with the comm-channel form of the shared text layer
// (usagecalc.FormatComm, 50 columns, ending in its own reply line), followed
// by this grammar's reply hint. An invalid form answers the usage lines
// without sending anything to the daemon.
package router

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/dmz006/datawatch/internal/usagecalc"
)

// usageUsageLines is the reply for a bare or invalid usage form: the grammar
// itself, one form per line.
const usageUsageLines = `usage: usage
usage: usage advice [variant=V] [policy=P] [lanes=N]
usage: usage reading <percent> [session=N] [llm=NAME]
usage: usage extra <points>
usage: usage work <points|clear>
usage: usage burn-guard
lanes=N on advice is a what-if, not saved.
A reading is stamped with the running lanes.`

// usageReplyHint closes every usage calculator reply: the forms the operator
// can send back, one per line, each within the comm channel's 50 columns.
const usageReplyHint = "reply with one of:\n  usage advice [variant=V] [policy=P] [lanes=N]\n  usage reading <pct> [session=N] [llm=E]\n  usage extra <pts>\n  usage work <pts|clear>\nlanes=N is a what-if, not saved."

// handleUsage serves the usage calculator grammar over the REST loopback.
func (r *Router) handleUsage(cmd Command) {
	switch cmd.UsageVerb {
	case "": // bare "usage" — the advice.
		fallthrough
	case "advice":
		q := url.Values{}
		if cmd.UsageVariant != "" {
			q.Set("variant", cmd.UsageVariant)
		}
		if cmd.UsagePolicy != "" {
			q.Set("policy", cmd.UsagePolicy)
		}
		if cmd.UsageLanesSet {
			q.Set("lanes", strconv.Itoa(cmd.UsageLanes))
		}
		r.replyUsageAdvice(q, "usage advice")
		return
	case "reading":
		body := map[string]any{
			"percent": cmd.UsagePercent,
			"source":  "typed",
		}
		// lanes=N is parsed for older callers but not sent: the daemon
		// stamps the reading with the Claude lanes running in the ledger.
		if cmd.UsageSession != nil {
			body["session_percent"] = *cmd.UsageSession
		}
		if cmd.UsageLLM != "" {
			body["llm"] = cmd.UsageLLM
		}
		jsonBody, _ := json.Marshal(body)
		if _, err := r.commJSON("POST", "/api/usage/readings", string(jsonBody)); err != nil {
			r.reply("usage reading failed", err.Error())
			return
		}
		ack := fmt.Sprintf("reading stored: %s%%", formatUsageNumber(cmd.UsagePercent))
		if cmd.UsageLLM != "" {
			ack += " for " + cmd.UsageLLM
		}
		r.replyUsageAdvice(nil, "usage reading", ack)
		return
	case "burn-guard":
		r.replyBurnGuard()
		return
	case "extra":
		jsonBody := fmt.Sprintf(`{"points":%s}`, formatJSONNumber(cmd.UsagePoints))
		if _, err := r.commJSON("PUT", "/api/usage/extra-credit", jsonBody); err != nil {
			r.reply("usage extra failed", err.Error())
			return
		}
		ack := fmt.Sprintf("extra credit set to %s points", formatUsageNumber(cmd.UsagePoints))
		r.replyUsageAdvice(nil, "usage extra", ack)
		return
	case "work":
		if !cmd.UsageClear {
			jsonBody := fmt.Sprintf(`{"points":%s}`, formatJSONNumber(cmd.UsagePoints))
			if _, err := r.commJSON("PUT", "/api/usage/remaining-work", jsonBody); err != nil {
				r.reply("usage work failed", err.Error())
				return
			}
			ack := fmt.Sprintf("remaining work set to %s points", formatUsageNumber(cmd.UsagePoints))
			r.replyUsageAdvice(nil, "usage work", ack)
			return
		}
		// POST /api/usage/readings / PUT /api/usage/remaining-work keep the
		// typed figure; DELETE clears it, after which the estimate stands in.
		if _, err := r.commJSON("DELETE", "/api/usage/remaining-work", ""); err != nil {
			r.reply("usage work failed", err.Error())
			return
		}
		ack := "remaining work cleared; the per-task estimate stands in"
		r.replyUsageAdvice(nil, "usage work", ack)
		return
	default: // "invalid"
		r.reply("usage", usageUsageLines)
	}
}

// replyUsageAdvice fetches the daemon's current advice (with the per-call
// overrides of the advice verb) and replies with the comm-channel form of
// the shared text layer, closing with the grammar's reply hint. Writes are
// acknowledged first, then shown by the refreshed advice.
func (r *Router) replyUsageAdvice(q url.Values, label string, acks ...string) {
	body, err := r.commGet("/api/usage/advice", q)
	if err != nil {
		r.reply(label, err.Error())
		return
	}
	var resp usagecalc.Response
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		r.reply(label, "advice reply could not be read: "+err.Error())
		return
	}
	text := usagecalc.FormatComm(resp)
	if len(acks) > 0 && acks[0] != "" {
		text = acks[0] + "\n" + text
	}
	text = text[:len(text)-1] + "\n" + usageReplyHint + "\n"
	r.reply(label, text)
}

// formatUsageNumber renders a points/percent figure the way the shared text
// layer does it (two significant fraction digits, no trailing zeros), so the
// acknowledgement line matches the advice's numbers (usagecalc/text.go).
func formatUsageNumber(v float64) string {
	return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64)
}

// formatJSONNumber renders a figure for a JSON body (no locale, no trailing
// fraction surprises): integers without a fraction part.
func formatJSONNumber(v float64) string {
	if v == float64(int64(v)) {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// burnGuardStatusView is the part of GET /api/usage/burn-guard the comm reply shows.
type burnGuardStatusView struct {
	Enabled bool     `json:"enabled"`
	State   string   `json:"state"`
	Level   int      `json:"level"`
	Rung    string   `json:"rung"`
	Applied []string `json:"applied"`
	Line    *float64 `json:"line"`
	Margin  *float64 `json:"margin"`

	LastProjection *struct {
		Needs       string `json:"needs"`
		Estimated   bool   `json:"estimated"`
		Basis       string `json:"basis"`
		BurnUnknown bool   `json:"burn_unknown"`
		TokensSince *struct {
			Used      float64 `json:"used"`
			Projected float64 `json:"projected"`
		} `json:"tokens_since_reset"`
		JobLimit *struct {
			Unknown       bool    `json:"unknown"`
			Projected     float64 `json:"projected"`
			PointsPerHour float64 `json:"points_per_hour"`
			OverBy        float64 `json:"over_by"`
			Over          bool    `json:"over"`
		} `json:"job_limit"`
		Projected     float64 `json:"projected"`
		PointsPerHour float64 `json:"points_per_hour"`
		Over          bool    `json:"over"`
		OverBy        float64 `json:"over_by"`
	} `json:"last_projection"`
	LastDecision *struct {
		Direction string `json:"direction"`
		Rung      string `json:"rung"`
	} `json:"last_decision"`
	LastError string `json:"last_error"`

	// Pace is the pace policy block: its mode, the holds it keeps and its newest decisions.
	Pace *struct {
		Mode      string `json:"mode"`
		Enforcing bool   `json:"enforcing"`
		Entries   []struct {
			LLM       string `json:"llm"`
			Held      bool   `json:"held"`
			WouldHold bool   `json:"would_hold"`
			Rule      string `json:"rule"`
			Last      struct {
				Reason string `json:"reason"`
			} `json:"last"`
		} `json:"entries"`
	} `json:"pace"`
}

// replyBurnGuard mirrors the burn guard status: state, rung, last projection against
// the line and margin, and the last decision. It proxies the same REST route the CLI
// and the MCP tool use.
func (r *Router) replyBurnGuard() {
	body, err := r.commGet("/api/usage/burn-guard", nil)
	if err != nil {
		r.reply("usage burn-guard failed", err.Error())
		return
	}
	var st burnGuardStatusView
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		r.reply("usage burn-guard", "status could not be read: "+err.Error())
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "burn guard: %s", st.State)
	if !st.Enabled {
		b.WriteString(" (disabled)")
	}
	b.WriteString("\n")
	if st.Rung != "" {
		fmt.Fprintf(&b, "rung: %s (level %d: %s)\n", st.Rung, st.Level, strings.Join(st.Applied, ", "))
	} else {
		b.WriteString("rung: none in force\n")
	}
	if p := st.LastProjection; p != nil && p.Needs == "" && p.BurnUnknown {
		fmt.Fprintf(&b, "projected: unknown\nburn: unknown\n%s\n", p.Basis)
	} else if p != nil && p.Needs == "" {
		fmt.Fprintf(&b, "projected: %s%% at reset\n", formatUsageNumber(p.Projected))
		if st.Line != nil && st.Margin != nil {
			fmt.Fprintf(&b, "line: %s%%, margin: %s pts\n", formatUsageNumber(*st.Line), formatUsageNumber(*st.Margin))
		}
		fmt.Fprintf(&b, "burn: %s pts/h, %s\n", formatUsageNumber(p.PointsPerHour), overUnder(p.Over, p.OverBy))
		if p.Estimated {
			b.WriteString("estimated from tokens since the reset; enter a reading to correct it\n")
		}
		if p.Basis != "" {
			b.WriteString(p.Basis + "\n")
		}
	} else if p != nil {
		fmt.Fprintf(&b, "no projection yet: %s\n", p.Needs)
		if f := p.TokensSince; f != nil {
			fmt.Fprintf(&b, "from tokens: %s used, %s at reset (not acted on)\n%s\n",
				formatUsageNumber(f.Used), formatUsageNumber(f.Projected), p.Basis)
		}
	} else {
		b.WriteString("no projection yet\n")
	}
	if p := st.LastProjection; p != nil && p.Needs == "" && p.JobLimit != nil {
		figure := "unknown"
		if l := p.JobLimit; !l.Unknown {
			figure = fmt.Sprintf("%s%% at reset, %s pts/h, %s", formatUsageNumber(l.Projected),
				formatUsageNumber(l.PointsPerHour), overUnder(l.Over, l.OverBy))
		}
		fmt.Fprintf(&b, "can restrict jobs: only the week average since the reset (at least 3 hours): %s\n"+
			"the projection and burn above are estimates; limits on points actually used apply at once\n", figure)
	}
	if d := st.LastDecision; d != nil {
		fmt.Fprintf(&b, "last decision: %s", d.Direction)
		if d.Rung != "" {
			fmt.Fprintf(&b, " %s", d.Rung)
		}
		b.WriteString("\n")
	}
	if pc := st.Pace; pc != nil {
		fmt.Fprintf(&b, "pace policy: %s\n", pc.Mode)
		anyHeld := false
		for _, e := range pc.Entries {
			switch {
			case e.Held:
				anyHeld = true
				fmt.Fprintf(&b, "  %s held on %s: %s\n", e.LLM, e.Rule, e.Last.Reason)
			case e.WouldHold:
				fmt.Fprintf(&b, "  %s would hold on %s (shadow, nothing is held): %s\n", e.LLM, e.Rule, e.Last.Reason)
			}
		}
		if !anyHeld {
			b.WriteString("  no new work is held\n")
		}
	}
	if st.LastError != "" {
		fmt.Fprintf(&b, "last error: %s\n", st.LastError)
	}
	r.reply("usage burn-guard", b.String())
}

func overUnder(over bool, by float64) string {
	if over {
		return formatUsageNumber(by) + " pts over target"
	}
	return formatUsageNumber(-by) + " pts under target"
}
