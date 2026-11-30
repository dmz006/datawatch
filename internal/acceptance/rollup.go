package acceptance

import (
	"fmt"
	"regexp"
	"time"
)

// Status is how a whole list reads.
type Status string

// The statuses. Only StatusDone and StatusDoneAccepted are done.
const (
	StatusNoCriteria  Status = "no_criteria"
	StatusDraft       Status = "draft"
	StatusOpen        Status = "open"
	StatusWaiting     Status = "waiting"
	StatusNotMet      Status = "not_met"
	StatusAskChanged  Status = "ask_changed"
	StatusReportOnly  Status = "failure_reported_still_broken"
	StatusThinList    Status = "thin_list"
	StatusNotReviewed Status = "met_not_reviewed"
	// StatusChangedList is met on a list changed after it was fixed that
	// nobody but the worker has reviewed, or whose changes drop or weaken part
	// of the request and wait for the operator. It is not done.
	StatusChangedList Status = "met_on_changed_list"
	// StatusNeedsRun: everything is answered, and no run has read the current
	// versions since. It is not done.
	StatusNeedsRun     Status = "answered_not_checked"
	StatusDoneAccepted Status = "done_accepted"
	StatusDone         Status = "done"
	StatusDelivered    Status = "delivered"
	StatusFiled        Status = "filed"
)

var statusLabels = map[Status]string{
	StatusNoCriteria:   "no criteria",
	StatusDraft:        "draft: not fixed yet",
	StatusOpen:         "open",
	StatusWaiting:      "waiting",
	StatusNotMet:       "not met",
	StatusAskChanged:   "the ask changed; the list has not been revised",
	StatusReportOnly:   "failure now reported, still broken",
	StatusThinList:     "the list is too thin for the ask",
	StatusNotReviewed:  "met, but nobody has checked that the list covers the ask",
	StatusChangedList:  "met on a changed list that still waits for a review (not plain done)",
	StatusNeedsRun:     "answered, but datawatch has not checked the current versions since (not done)",
	StatusDoneAccepted: "done, accepted without proof",
	StatusDone:         "done",
	StatusDelivered:    "delivered (not the same as done)",
	StatusFiled:        "filed (not the same as done)",
}

// ItemRead is how one item reads now.
type ItemRead struct {
	ID       string `json:"id"`
	Result   Result `json:"result"`
	Accepted bool   `json:"accepted_without_proof,omitempty"`
	// Claim is an answer or acceptance that does not count because datawatch
	// cannot show it came from someone other than the doer.
	Claim   string `json:"claim,omitempty"`
	Changed string `json:"changed,omitempty"` // added or altered since revision 1
	// AskSays are the sentences of the ask a drafted item quotes, as the ask
	// has them, to be shown beside the drafter's suggested wording.
	AskSays []string `json:"ask_says,omitempty"`
}

// Rollup is the reading of a whole list.
type Rollup struct {
	Status Status `json:"status"`
	Label  string `json:"label"`
	// Done is true only when every item is met or accepted on the current
	// version; PlainDone only when nothing was accepted without proof.
	Done      bool `json:"done"`
	PlainDone bool `json:"plain_done"`
	// FinishedNotAccepted says something reported the work finished and the
	// list does not read done.
	FinishedNotAccepted bool `json:"finished_not_accepted,omitempty"`
	// ForOperator says why this waits for the operator: a change drops or
	// weakens part of the request.
	ForOperator string     `json:"for_operator,omitempty"`
	Reasons     []string   `json:"reasons,omitempty"`
	Items       []ItemRead `json:"items,omitempty"`
}

func status(s Status, reasons ...string) Rollup {
	return Rollup{Status: s, Label: statusLabels[s], Reasons: reasons, Done: s == StatusDone || s == StatusDoneAccepted, PlainDone: s == StatusDone}
}

// effective is how an item reads now. Only an explicit, current result with
// evidence counts as met; everything else is not met.
func effective(l *List, it Item) ItemRead {
	r := ItemRead{ID: it.ID}
	st := l.State[it.ID]
	if st == nil {
		r.Result = Result{Value: ResultUnchecked}
		return r
	}
	res := st.Result
	switch res.Value {
	case ResultUnchecked, ResultNotMet, ResultCannotTell:
	case ResultMet:
		if len(res.Evidence) == 0 {
			res = cannot("a met result without evidence does not count")
		}
	default:
		res = Result{Value: ResultUnchecked, Reason: "no explicit result"}
	}
	if res.Value != ResultUnchecked && res.Subject != "" && st.CurrentSubject != "" && res.Subject != st.CurrentSubject {
		res = Result{Value: ResultUnchecked, Reason: "stale: the subject changed since this result"}
	}
	r.Result = res
	if c := st.Confirm; c != nil && !c.Counts {
		answer := "not met"
		if c.Yes {
			answer = "met"
		}
		r.Claim = fmt.Sprintf("claimed %s by %s; datawatch cannot show this is not the doer", answer, callerText(c.By))
	}
	if a := st.Accept; a != nil {
		if a.Counts {
			// A met result that was already true before the work shows no
			// work, so it too can be accepted without proof.
			r.Accepted = res.Value != ResultMet || res.AlreadyTrue
		} else {
			r.Claim = fmt.Sprintf("acceptance claimed by %s; datawatch cannot show this is not the doer", callerText(a.By))
		}
	}
	return r
}

func callerText(c Caller) string {
	observed, claimed := c.Observed, "no name given"
	if observed == "" {
		observed = "unknown caller"
	}
	if c.Claimed != "" {
		claimed = fmt.Sprintf("%q", c.Claimed)
	}
	return fmt.Sprintf("%s (observed: %s)", claimed, observed)
}

var reportOnlyWords = regexp.MustCompile(`(?i)\b(or|otherwise|else|failing that)\b[^.;]*\b(alerts?|reports?|reported|logs?|logged|notif\w*|warns?|warning|says?|explains?|records?|surfac\w*|raises?|raised|flags?|flagged|tells?|why)\b`)

// reportOnly reports whether an item can be satisfied by only saying that
// something failed.
func reportOnly(it Item) bool {
	return it.ReportOnly || it.Source != SourceDefault && reportOnlyWords.MatchString(it.Statement)
}

func allReceipt(items []Item) bool {
	for _, it := range items {
		if it.Method != MethodReceipt {
			return false
		}
	}
	return true
}

func thinList(l *List) bool {
	if l.Kind == KindDelivery {
		return false
	}
	for _, it := range l.Items {
		if it.Source != SourceDefault && it.Method != MethodReceipt {
			return false
		}
	}
	return true
}

// covered reports whether someone other than the doer found that the current
// list covers the whole ask.
func covered(l *List) bool {
	h := l.Hash()
	// A person who said this exact list falls short is not overruled by a
	// reviewer.
	if l.refused(coverageItem, h) {
		return false
	}
	if l.ReviewedHash == h {
		return true
	}
	c := l.Coverage
	return c != nil && c.Counts && c.Yes && c.Subject == h
}

// mustShowChange reports whether an item is datawatch's own sight of a change:
// a command or state item that has to differ from the start.
func mustShowChange(it Item) bool {
	base, _ := it.methodBase()
	return (base == MethodCommand || base == MethodState) && (it.Change || it.Before != BeforeNone)
}

// versionBound reports whether an item's result belongs to a version.
func versionBound(it Item) bool {
	base, name := it.methodBase()
	switch base {
	case MethodCommand, MethodReview:
		return true
	case MethodState:
		return name == "file" || name == "build_commit"
	case MethodConfirm:
		return readsThePlace(it.Effect)
	}
	return false
}

// needsRun reports whether closing the list depends on something only a run
// reads: any item that is not accepted without proof, except a person's answer
// that is not about a version of the work.
func (l *List) needsRun() bool {
	for _, it := range l.Items {
		if base, _ := it.methodBase(); (base != MethodConfirm || versionBound(it)) && !effective(l, it).Accepted {
			return true
		}
	}
	return false
}

// boundToVersions reports whether every met result that belongs to a version
// names it, and it is the version last read.
func (l *List) boundToVersions() bool {
	for _, it := range l.Items {
		if r := effective(l, it); !versionBound(it) || r.Accepted || r.Result.Value != ResultMet {
			continue
		}
		if st := l.State[it.ID]; st.Result.Subject == "" || st.Result.Subject != st.CurrentSubject {
			return false
		}
	}
	return true
}

// labelFinishedNotAccepted is how unfinished work reads once something has
// reported it finished. A report of "done" never makes anything done.
const labelFinishedNotAccepted = "finished, not accepted"

// Read says how a list reads. A list that a run has not closed since its last
// answer is not done, however its stored results look. A nil list reads "no
// criteria".
func Read(l *List) Rollup {
	r := readClosed(l)
	if l != nil && !l.ClaimedDoneAt.IsZero() && !r.Done {
		r.FinishedNotAccepted, r.Label = true, labelFinishedNotAccepted
	}
	return r
}

func readClosed(l *List) Rollup {
	r := rollUp(l)
	if r.Done && l.ClosedAt.IsZero() && l.needsRun() {
		out := status(StatusNeedsRun)
		out.Items, out.ForOperator = r.Items, r.ForOperator
		return out
	}
	return r
}

// rollUp rolls the stored results up.
func rollUp(l *List) Rollup {
	if l == nil || len(l.Items) == 0 {
		return status(StatusNoCriteria)
	}
	var items []ItemRead
	changes := l.ChangesSinceFirst()
	added, altered := map[string]bool{}, map[string]bool{}
	for _, id := range changes.Added {
		added[id] = true
	}
	for _, id := range changes.Altered {
		altered[id] = true
	}
	var notMet, open, waits, accepted, reportItems []string
	for _, it := range l.Items {
		r := effective(l, it)
		switch {
		case added[it.ID]:
			r.Changed = "added"
		case altered[it.ID]:
			r.Changed = "altered"
		}
		if it.Source == SourcePlanner {
			r.AskSays = askSentencesQuoted(l.Ask, it.From)
		}
		items = append(items, r)
		if reportOnly(it) {
			reportItems = append(reportItems, it.ID)
		}
		switch {
		case r.Accepted:
			accepted = append(accepted, it.ID)
		case r.Result.Value == ResultMet:
		case r.Result.Value == ResultNotMet:
			notMet = append(notMet, it.ID)
		case r.Result.Waiting != nil:
			waits = append(waits, it.ID)
		default:
			open = append(open, it.ID)
		}
	}
	pending, forOperator := "", ""
	if l.Frozen() {
		pending, forOperator = changesPending(l, changes)
	}
	roll := func(s Status, reasons ...string) Rollup {
		out := status(s, reasons...)
		out.Items, out.ForOperator = items, forOperator
		return out
	}
	alreadyTrue, workShown, workAccepted := false, false, false
	for i, r := range items {
		switch {
		case r.Accepted:
			workAccepted = workAccepted || mustShowChange(l.Items[i])
		case r.Result.Value == ResultMet:
			alreadyTrue = alreadyTrue || r.Result.AlreadyTrue
			workShown = workShown || mustShowChange(l.Items[i]) && !r.Result.AlreadyTrue
		}
	}
	// Once a check turns out to have been true before the work, only a check
	// that had to see a change can show there was any, and a person's yes
	// cannot. Only accepting that missing proof without proof ends this: the
	// already true check, or a check that had to see the change. Accepting any
	// other item does not.
	nothingShown := alreadyTrue && !workShown && !workAccepted
	satisfied := len(notMet)+len(open)+len(waits) == 0
	switch {
	case !l.Frozen():
		return roll(StatusDraft)
	case len(notMet) > 0:
		return roll(StatusNotMet, notMet...)
	case l.Ask.Hash != l.RevisedAskHash:
		return roll(StatusAskChanged)
	}
	if l.Kind == KindDelivery && allReceipt(l.Items) && satisfied && len(accepted) == 0 {
		if l.Source == "intake" {
			return roll(StatusFiled)
		}
		return roll(StatusDelivered)
	}
	switch {
	case len(open) > 0:
		return roll(StatusOpen, append(open, waits...)...)
	case len(waits) > 0:
		return roll(StatusWaiting, waits...)
	case (l.Kind == KindChange || l.Kind == KindOther) && len(reportItems) > 0:
		// An unknown source may well be a bug, so it is held to the same rule.
		return roll(StatusReportOnly, reportItems...)
	case l.Kind != KindDelivery && nothingShown:
		return roll(StatusOpen, "a check was already true at the start and no check shows that work was done; a person's yes does not show it")
	case allReceipt(l.Items):
		return roll(StatusThinList, "only receipt items")
	case thinList(l):
		return roll(StatusThinList, "only default or receipt items")
	case !covered(l):
		return roll(StatusNotReviewed)
	case pending != "":
		return roll(StatusChangedList, append(describeChanges(changes, accepted), pending)...)
	case len(accepted) > 0:
		// A reviewed change stays shown beside the reading.
		return roll(StatusDoneAccepted, append(describeChanges(changes, nil), accepted...)...)
	}
	return roll(StatusDone, describeChanges(changes, nil)...)
}

func describeChanges(c Changes, accepted []string) []string {
	var out []string
	for _, id := range c.Added {
		out = append(out, "added "+id)
	}
	for _, id := range c.Altered {
		out = append(out, "altered "+id)
	}
	for _, it := range c.Removed {
		out = append(out, "removed "+it.ID)
	}
	if c.AskText {
		out = append(out, "ask changed")
	}
	if c.Reviewer {
		out = append(out, "reviewer settings changed")
	}
	for _, id := range accepted {
		out = append(out, "accepted without proof "+id)
	}
	return out
}

// Due is the early warning for a list with a needed-by time.
func Due(l *List, now time.Time, warn time.Duration) string {
	switch {
	case l == nil || l.NeededBy.IsZero() || Read(l).Done:
		return ""
	case now.After(l.NeededBy):
		return "overdue"
	case l.NeededBy.Sub(now) <= warn:
		return "due_soon"
	}
	return ""
}
