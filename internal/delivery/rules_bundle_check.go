package delivery

import (
	"sort"
	"time"
)

const InvRulesVersion = "I14"

const (
	RulesCannotTell     = "rules_version_cannot_tell"
	RulesVersionMissing = "rules_version_missing"
	RulesRequestMissing = "rules_request_missing"
)

type RulesFact struct {
	SessionID string
	Since     time.Time
	Given     string
	Current   string
	Requested string
}

func RulesVersionCandidates(facts []RulesFact) []Candidate {
	var out []Candidate
	for _, f := range facts {
		var code string
		switch {
		case f.Current == "":
			code = RulesCannotTell
		case f.Given == "":
			code = RulesVersionMissing
		case f.Given != f.Current && f.Requested != f.Current:
			code = RulesRequestMissing
		default:
			code = ""
		}
		if code == "" {
			continue
		}
		out = append(out, Candidate{
			Kind:      KindSession,
			ID:        f.SessionID,
			State:     code,
			Invariant: InvRulesVersion,
			Problem:   code,
			Since:     f.Since,
			WaitsOn:   WaitsOnOperator,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
