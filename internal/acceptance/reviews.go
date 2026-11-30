// The two reviews beside the items: whether a list covers its ask, and whether
// a changed list still asks for everything. Also what a changed list waits for.

package acceptance

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// ErrNoReviewer means no independent reviewer or drafter can be used now.
var ErrNoReviewer = errors.New("no reviewer")

// listCheck asks the reviewer what in the ask has no item. A list is checked
// once for each list hash and reviewer settings, with bounded retries after a
// run that failed.
func (e *evaluator) listCheck(ctx context.Context, l *List) {
	lr, ok := e.reviewer.(ListReviewer)
	if !ok || unavailable(e.reviewer) != "" {
		return
	}
	sentences := AskSentences(l.textToCover())
	if len(sentences) == 0 || allReceipt(l.Items) {
		return
	}
	hash, settings := l.Hash(), e.reviewer.Settings()
	at := slices.IndexFunc(l.ListChecks, func(c ListCheck) bool { return c.Hash == hash && c.Settings == settings })
	tries := 0
	if at >= 0 {
		if c := l.ListChecks[at]; !c.Infra || c.Tries > e.set.InfraRetries {
			return
		}
		tries = l.ListChecks[at].Tries
	}
	if _, _, held := e.reviewer.Held(); held {
		return
	}
	who := doers(l)
	reply, err := lr.CheckList(ctx, ListCheckRequest{RequestID: l.RequestID, Ask: askFullText(l.Ask), Sentences: sentences, Items: l.Items, Doers: who})
	c := ListCheck{Hash: hash, Settings: settings, Run: reply.Run, At: e.now()}
	fail := func(why string) { c.Infra, c.Reason, c.Tries = true, why, tries+1 }
	switch {
	case err != nil:
		fail("the list check failed: " + err.Error())
	default:
		if why := checkRun(reply.Run, who); why != "" {
			fail(why)
		} else if reply.InputCut {
			c.Reason = cutInput
		} else if why := judgeList(l, sentences, reply, &c); why != "" {
			fail(why)
		}
	}
	if at >= 0 {
		l.ListChecks[at] = c
	} else {
		l.ListChecks = append(l.ListChecks, c)
	}
	setReviewed(l, hash)
}

// judgeList fills c from a reply, or says why the reply cannot be read. The
// list is complete only when every sentence is answered as covered by items
// that exist, nothing is missing or weak and the reviewer says that meeting
// the items would meet the ask.
func judgeList(l *List, sentences []string, r ListCheckReply, c *ListCheck) string {
	if r.Missing == nil || r.Satisfies == nil {
		return "the list check did not say what is missing and whether the items would meet the ask"
	}
	seen := map[int]bool{}
	var open []string
	for _, a := range r.Asks {
		if a.N < 1 || a.N > len(sentences) || seen[a.N] {
			return "the list check did not answer each sentence of the ask once"
		}
		seen[a.N] = true
		known := len(a.Items) > 0
		for _, id := range a.Items {
			_, it := l.item(id)
			known = known && it != nil
		}
		if !a.Covered || !known {
			open = append(open, sentences[a.N-1])
		}
	}
	if len(seen) != len(sentences) {
		return "the list check did not answer each sentence of the ask once"
	}
	c.Missing, c.Weak = union(open, r.Missing), r.Weak
	c.Complete = len(c.Missing) == 0 && len(c.Weak) == 0 && *r.Satisfies
	if !c.Complete {
		c.Reason = "the reviewer did not find that the list covers the whole ask"
	}
	return ""
}

// setReviewed marks the list reviewed only while every judgement of this exact
// list says it is complete: one that found a gap is not undone by asking
// again.
func setReviewed(l *List, hash string) {
	complete, gap := false, false
	for _, c := range l.ListChecks {
		if c.Hash == hash && !c.Infra {
			complete, gap = complete || c.Complete, gap || !c.Complete
		}
	}
	switch {
	case complete && !gap:
		l.ReviewedHash = hash
	case l.ReviewedHash == hash:
		l.ReviewedHash = ""
	}
}

// earlierItems are what an item was: as datawatch gave it, for a default, and
// as first fixed. The two differ when a default was changed before the start.
func earlierItems(l *List, id string) []Item {
	var out []Item
	list := l.DaemonDefaults
	if len(l.Revisions) > 0 {
		list = append(append([]Item(nil), list...), l.Revisions[0].Items...)
	}
	for _, it := range list {
		if it.ID == id {
			out = append(out, it)
		}
	}
	return out
}

// weakened says how a changed item asks for less than it did, by the rules
// datawatch can apply itself, or "". Wording is not judged here.
func weakened(was, is Item) string {
	var how []string
	add := func(bad bool, what string) {
		if bad {
			how = append(how, what)
		}
	}
	add(was.Source == SourceAsk && was.Statement != is.Statement, rewritten)
	add(was.Method != is.Method, "it is checked another way")
	add(was.Effect != is.Effect, "it has to be true in another place")
	add(was.Change && !is.Change, "it no longer has to show work")
	add(was.Negative && !is.Negative, "it no longer watches for something not happening")
	add(!was.ReportOnly && is.ReportOnly, "it now only reports a failure")
	add(was.Before != BeforeNone && was.Before != is.Before, "it no longer has to differ from the start")
	add(!strings.Contains(" "+normalizeAsk(is.From)+" ", " "+normalizeAsk(was.From)+" ") && normalizeAsk(was.From) != "", "it covers fewer words of the ask")
	add(was.Wait != nil && (is.Wait == nil || is.Wait.WindowSec < was.Wait.WindowSec || is.Wait.AfterSec < was.Wait.AfterSec || is.Wait.MaxGapSec > was.Wait.MaxGapSec), "it is watched for less")
	add(was.State != nil && (is.State == nil || *was.State != *is.State), "it looks for another value")
	if a := was.Check; a != nil {
		b := is.Check
		if b == nil {
			b = &CheckSpec{}
		}
		lost := len(union(b.Expect, a.Expect)) > len(union(b.Expect, nil)) || len(union(b.Inputs, a.Inputs)) > len(union(b.Inputs, nil))
		add(lost || a.Command != b.Command || a.Script != b.Script || a.ProjectCheck != b.ProjectCheck, "its saved check differs")
	}
	return strings.Join(how, "; ")
}

const rewritten = "it rewrites the words of the ask"

// wordsLost are the words of the ask that the list no longer holds as they
// were: a sentence no item quotes, or words added after the start whose item
// was reworded or is checked another way. Words added later have no first
// version to compare their item with.
func wordsLost(l *List) []string {
	first := map[string]bool{}
	if len(l.Revisions) > 0 {
		for _, it := range l.Revisions[0].Items {
			first[it.ID] = true
		}
	}
	var out []string
	for _, s := range AskSentences(l.textToCover()) {
		if !slices.ContainsFunc(l.Items, func(it Item) bool { return covers(it.From, s) }) {
			out = append(out, fmt.Sprintf("no item is left for the words %q", tail(s, 200)))
		}
		id := askItemID(s)
		if _, it := l.item(id); it != nil && !first[id] && (it.Statement != s || it.Method != MethodConfirm) {
			out = append(out, id+": "+rewritten)
		}
	}
	return out
}

// reductions are the changes that drop or weaken part of the request: what
// datawatch can see itself, and what a reviewer of this exact list found.
func reductions(l *List, c Changes, hash string) []string {
	var out []string
	for _, it := range c.Removed {
		out = append(out, "removed "+it.ID)
	}
	for _, id := range c.Altered {
		_, is := l.item(id)
		if is == nil {
			continue
		}
		for _, was := range earlierItems(l, id) {
			if how := weakened(was, *is); how != "" {
				out = append(out, id+": "+how)
				break
			}
		}
	}
	out = append(out, wordsLost(l)...)
	for _, check := range l.ChangeChecks {
		if check.Hash == hash {
			for _, id := range check.Reduces {
				out = union(out, []string{id + ": a reviewer found that it asks for less"})
			}
		}
	}
	return out
}

// byOperator reports whether an answer came from neither a session nor a model
// tool. It is what 10.0 can record about who answered; it is not proof.
func byOperator(c Caller) bool { return c.SessionID == "" && !c.ViaTool }

// alternativeWords mark a new item that offers another way out.
var alternativeWords = regexp.MustCompile(`(?i)\b(or|otherwise|else|failing that)\b`)

// onlyAdds reports whether adding items is all that was done to a fixed list,
// which needs no review. It is not so when: anything of the first list, the
// ask or the reviewer settings changed; an item added later was changed or
// removed afterwards; a new item offers an alternative ("or"); or a "no" on
// the changes, or a reviewer's finding of a reduction, was ever recorded and
// still stands.
func onlyAdds(l *List, c Changes) bool {
	if len(c.Added) == 0 || len(c.Removed) > 0 || len(c.Altered) > 0 || c.AskText || c.Reviewer {
		return false
	}
	added := map[string]bool{}
	for _, id := range c.Added {
		added[id] = true
		if _, it := l.item(id); it == nil || alternativeWords.MatchString(it.Statement) {
			return false
		}
	}
	first := map[string]bool{}
	for _, it := range l.Revisions[0].Items {
		first[it.ID] = true
	}
	for _, rev := range l.Revisions[1:] {
		for _, was := range rev.Items {
			if first[was.ID] {
				continue
			}
			if _, is := l.item(was.ID); !added[was.ID] || itemHash(*is) != itemHash(was) || is.Revision != was.Revision {
				return false
			}
		}
	}
	return !slices.ContainsFunc(l.Refusals, func(r Refusal) bool { return r.Item == changesItem }) &&
		!slices.ContainsFunc(l.ChangeChecks, func(c ChangeCheck) bool { return len(c.Reduces) > 0 })
}

// changesPending says why a changed list still waits for a review, or "" when
// nothing but items was added, or someone other than the worker has reviewed
// the changes. forOperator is set when a change drops or weakens part of the
// request: only the operator clears that.
func changesPending(l *List, c Changes) (why, forOperator string) {
	if !c.Any() {
		return "", ""
	}
	hash := l.Hash()
	seen := l.ChangesSeen
	current := seen != nil && seen.Counts && seen.Subject == hash
	if l.refused(changesItem, hash) {
		return "the changes were reviewed and refused", ""
	}
	if current && byOperator(seen.By) {
		return "", ""
	}
	if r := reductions(l, c, hash); len(r) > 0 {
		forOperator = "a change drops or weakens part of the request, so it is the operator's: " + strings.Join(r, ", ")
		return forOperator, forOperator
	}
	if current || onlyAdds(l, c) {
		return "", ""
	}
	keeps, other := false, false
	for _, check := range l.ChangeChecks {
		if check.Hash == hash && !check.Infra {
			keeps, other = keeps || check.Keeps, other || !check.Keeps
		}
	}
	if keeps && !other {
		return "", ""
	}
	return "nobody but the worker's side has reviewed the changes", ""
}

// changeReview asks the reviewer whether added and reworded items still ask
// for everything. It is not asked about a change that is already the
// operator's.
func (e *evaluator) changeReview(ctx context.Context, l *List) {
	cr, ok := e.reviewer.(ChangeReviewer)
	if !ok || unavailable(e.reviewer) != "" {
		return
	}
	changes := l.ChangesSinceFirst()
	why, forOperator := changesPending(l, changes)
	hash, settings := l.Hash(), e.reviewer.Settings()
	if why == "" || forOperator != "" || l.ChangesSeen != nil && l.ChangesSeen.Counts && l.ChangesSeen.Subject == hash {
		return
	}
	var list []ListChange
	for _, id := range changes.Added {
		if _, it := l.item(id); it != nil {
			list = append(list, ListChange{ID: id, Kind: "added", After: *it})
		}
	}
	for _, id := range changes.Altered {
		if _, it := l.item(id); it != nil {
			change := ListChange{ID: id, Kind: "altered", After: *it}
			if was := earlierItems(l, id); len(was) > 0 {
				change.Before = &was[0]
			}
			list = append(list, change)
		}
	}
	if len(list) == 0 {
		return
	}
	at := slices.IndexFunc(l.ChangeChecks, func(c ChangeCheck) bool { return c.Hash == hash && c.Settings == settings })
	tries := 0
	if at >= 0 {
		if c := l.ChangeChecks[at]; !c.Infra || c.Tries > e.set.InfraRetries {
			return
		}
		tries = l.ChangeChecks[at].Tries
	}
	if _, _, held := e.reviewer.Held(); held {
		return
	}
	who := doers(l)
	reply, err := cr.ReviewChanges(ctx, ChangeRequest{RequestID: l.RequestID, Ask: askFullText(l.Ask), Changes: list, Doers: who})
	c := ChangeCheck{Hash: hash, Settings: settings, Run: reply.Run, At: e.now()}
	fail := func(why string) { c.Infra, c.Reason, c.Tries = true, why, tries+1 }
	switch {
	case err != nil:
		fail("the change review failed: " + err.Error())
	default:
		if why := checkRun(reply.Run, who); why != "" {
			fail(why)
		} else if reply.InputCut {
			c.Reason = cutInput
		} else if why := judgeChanges(list, reply.Answers, &c); why != "" {
			fail(why)
		}
	}
	if at >= 0 {
		l.ChangeChecks[at] = c
	} else {
		l.ChangeChecks = append(l.ChangeChecks, c)
	}
}

func judgeChanges(asked []ListChange, answers []ChangeEffect, c *ChangeCheck) string {
	want := map[string]bool{}
	for _, x := range asked {
		want[x.ID] = true
	}
	keeps := true
	for _, a := range answers {
		if !want[a.ID] {
			return "the change review did not answer every change once and nothing else"
		}
		delete(want, a.ID)
		switch a.Effect {
		case EffectKeeps:
		case EffectReduces:
			keeps = false
			c.Reduces = append(c.Reduces, a.ID)
		case EffectCannotTell:
			keeps = false
			c.Reason = fmt.Sprintf("the reviewer cannot tell about %s", a.ID)
		default:
			return "the change review's reply could not be read"
		}
	}
	if len(want) > 0 {
		return "the change review did not answer every change"
	}
	c.Keeps = keeps
	return ""
}
