package delivery

import (
	"context"
	"time"
)

type RulesRecipient struct {
	SessionID string
	Role      string
	Project   string
	Started   time.Time
	Given     string
	GivenAt   time.Time
	Inputs    []RuleInput
	Uncovered []string
}

type RulesRecipients interface {
	Recipients(ctx context.Context) ([]RulesRecipient, error)
}

type RulesRequests interface {
	RulesCreator
	List(ctx context.Context, c Caller, f RequestFilter) ([]RequestView, error)
}

type RulesPass struct {
	Start      RulesStartStore
	Recipients RulesRecipients
	Requests   RulesRequests
	Alarm      RulesAlarm
	Now        func() time.Time
}

type RulesPassResult struct {
	Created    int
	Waiting    int
	Candidates []Candidate
}

var rulesPassCaller = Caller{Kind: CallerDatawatch, Surface: SurfaceDaemon}

func RunRulesPass(ctx context.Context, p RulesPass) (RulesPassResult, error) {
	var res RulesPassResult
	recips, err := p.Recipients.Recipients(ctx)
	if err != nil {
		return res, err
	}
	currents := make(map[string]string, len(recips))
	texts := make(map[string]string, len(recips))
	sessions := make([]RulesSessionVersion, 0, len(recips))
	for _, r := range recips {
		b, err := BuildRulesBundle(ctx, r.Inputs, r.Uncovered, r.Role, r.Project)
		if err != nil {
			return res, err
		}
		currents[r.SessionID] = b.Version
		texts[r.SessionID] = b.Text
		sessions = append(sessions, RulesSessionVersion{SessionID: r.SessionID, Started: r.Started, Current: b.Version, Given: r.Given})
	}
	baselines, err := RulesBaselines(p.Start, sessions, p.Now())
	if err != nil {
		return res, err
	}
	all, err := p.Requests.List(ctx, rulesPassCaller, RequestFilter{})
	if err != nil {
		return res, err
	}
	var pending []CreateInput
	for _, r := range recips {
		in, needed, err := NextRulesRequest(r.SessionID, baselines[r.SessionID], r.GivenAt, currents[r.SessionID], texts[r.SessionID], all)
		if err != nil {
			return res, err
		}
		if needed {
			pending = append(pending, in)
		}
	}
	created, err := CreateRulesRequests(ctx, p.Requests, p.Alarm, pending)
	res.Created, res.Waiting = created.Created, created.Waiting
	if err != nil {
		return res, err
	}
	all, err = p.Requests.List(ctx, rulesPassCaller, RequestFilter{})
	if err != nil {
		return res, err
	}
	facts := make([]RulesFact, 0, len(recips))
	for _, r := range recips {
		requested, _, err := NewestRulesVersion(r.SessionID, all)
		if err != nil {
			return res, err
		}
		if rulesNothingToTell(texts[r.SessionID], requested, baselines[r.SessionID]) {
			continue
		}
		facts = append(facts, RulesFact{SessionID: r.SessionID, Since: r.Started, Given: r.Given, Current: currents[r.SessionID], Requested: requested})
	}
	res.Candidates = RulesVersionCandidates(facts)
	return res, nil
}
