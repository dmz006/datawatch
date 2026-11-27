// Drafting: a drafter proposes items for the parts of an ask that have none,
// before the list is fixed. It only adds. It cannot replace or remove an
// item, supply a command, or put words in the operator's mouth.

package acceptance

import (
	"context"
	"fmt"
	"strings"
)

const maxDraftItems = 30

// draftCaller is how a drafted change is recorded.
var draftCaller = Caller{Claimed: "drafter", Observed: "datawatch"}

// takeProposal turns a proposal into an item, or says why it is not taken.
func takeProposal(l *List, p DraftItem, checks map[string]ProjectCheck) (Item, string) {
	it := Item{ID: strings.TrimSpace(p.ID), Statement: strings.TrimSpace(p.Statement), From: strings.TrimSpace(p.From),
		Method: strings.TrimSpace(p.Method), Effect: strings.TrimSpace(p.Effect), Source: SourcePlanner}
	name, isCheck := strings.CutPrefix(it.Method, projectMethodPrefix)
	_, known := checks[name]
	_, have := l.item(it.ID)
	switch {
	case it.ID == "" || it.ID == coverageItem || it.ID == changesItem:
		return it, "an item needs an id that is not reserved"
	case have != nil:
		return it, "a drafter cannot replace an item"
	case it.Method != MethodReview && it.Method != MethodConfirm && (!isCheck || !known):
		return it, "a drafter may propose only review, confirm or a registered project check"
	case it.From == "" || !strings.Contains(askFullText(l.Ask), it.From):
		return it, "\"from\" has to quote the ask word for word"
	case it.Statement == "":
		return it, "an item needs a statement"
	}
	it.Checker = map[string]string{MethodReview: "reviewer", MethodConfirm: "operator"}[it.Method]
	if isCheck {
		it.Checker = "datawatch"
	}
	return it, ""
}

// Draft asks the drafter for items for the uncovered parts of a draft list's
// ask. Each version of the ask is drafted once; a run that failed may be tried
// again within the retry limit.
func (s *Service) Draft(ctx context.Context, id string) (*List, []Rejected, error) {
	s.evalMu.Lock()
	defer s.evalMu.Unlock()
	set := s.settings()
	l, err := s.Get(id)
	if err != nil {
		return nil, nil, err
	}
	if l.Frozen() {
		return nil, nil, invalid("drafting is only before the list is fixed")
	}
	if s.o.Drafter == nil {
		return nil, nil, fmt.Errorf("%w: no drafter is wired", ErrNoReviewer)
	}
	if why := unavailable(s.o.Drafter); why != "" {
		return nil, nil, fmt.Errorf("%w: %s", ErrNoReviewer, why)
	}
	uncovered := unmappedAsks(l.textToCover(), l.Items)
	if len(uncovered) == 0 || l.DraftedAsk == l.Ask.Hash || l.DraftTries > set.InfraRetries {
		return l, nil, nil
	}
	if s.o.Reviewer != nil {
		if reason, until, held := s.o.Reviewer.Held(); held {
			return nil, nil, fmt.Errorf("%w: held for usage until %s: %s", ErrNoReviewer, until.Format("2006-01-02 15:04"), reason)
		}
	}
	var names []string
	for n := range set.ProjectChecks {
		names = append(names, n)
	}
	who := doers(l)
	reply, err := s.o.Drafter.Draft(ctx, DraftRequest{RequestID: id, Ask: askFullText(l.Ask), Uncovered: uncovered, Items: l.Items, ProjectChecks: names, Doers: who})
	if err == nil {
		if why := checkRun(reply.Run, who); why != "" {
			err = fmt.Errorf("%s", why)
		}
	}
	if err != nil {
		if _, serr := s.mutate(id, func(l *List) error { l.DraftTries++; return nil }); serr != nil {
			return nil, nil, serr
		}
		return nil, nil, fmt.Errorf("the draft run failed: %w", err)
	}
	var take []Item
	var rejected []Rejected
	probe := *l
	probe.Items = append([]Item(nil), l.Items...)
	for _, p := range reply.Items {
		it, why := takeProposal(&probe, p, set.ProjectChecks)
		if why == "" && len(take) >= maxDraftItems {
			why = fmt.Sprintf("more than %d items", maxDraftItems)
		}
		if why != "" {
			rejected = append(rejected, Rejected{ID: it.ID, Why: why})
			continue
		}
		take, probe.Items = append(take, it), append(probe.Items, it)
	}
	if len(take) > 0 {
		if l, err = s.Edit(ctx, EditInput{RequestID: id, Upsert: take, Hash: l.Hash(), Words: "drafted items"}, draftCaller); err != nil {
			return nil, rejected, err
		}
	}
	l, err = s.mutate(id, func(l *List) error { l.DraftedAsk, l.DraftTries = l.Ask.Hash, 0; return nil })
	return l, rejected, err
}

// CheckList asks the reviewer now whether a list covers its ask. The plan
// review calls this before a list is fixed.
func (s *Service) CheckList(ctx context.Context, id string) (*List, error) {
	s.evalMu.Lock()
	defer s.evalMu.Unlock()
	set := s.settings()
	l, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if _, ok := s.o.Reviewer.(ListReviewer); !ok {
		return nil, fmt.Errorf("%w: none is wired", ErrNoReviewer)
	}
	if why := unavailable(s.o.Reviewer); why != "" {
		return nil, fmt.Errorf("%w: %s", ErrNoReviewer, why)
	}
	serial := l.Serial
	s.evaluatorFor(set, nil).listCheck(ctx, l)
	if err := s.lock(); err != nil {
		return nil, err
	}
	defer s.mu.Unlock()
	cur, ok := s.data.Lists[id]
	if !ok || cur.Serial != serial {
		return nil, ErrListChanged
	}
	return s.commit(l, len(cur.History), false)
}
