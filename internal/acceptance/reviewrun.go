// The reviewer run: who may review, which models, what the reviewer is shown,
// and one run for all of a request's judged items.

package acceptance

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// maxMaterial is the most work a reviewer is shown in one run. More than this
// is not cut down to fit: the items then read cannot tell.
const maxMaterial = 200_000

// allowedModel matches the names of Claude Sonnet and Haiku models only.
var allowedModel = regexp.MustCompile(`^(?:claude-)?(?:\d+-(?:\d+-)?)?(sonnet|haiku)(?:-\d+)*(?:-latest)?$`)

func modelFamily(model string) string {
	m := allowedModel.FindStringSubmatch(strings.ToLower(strings.TrimSpace(model)))
	if m == nil {
		return ""
	}
	return m[1]
}

// ValidateReviewerModel allows Claude Sonnet and Haiku and nothing else. Opus
// is never a reviewer.
func ValidateReviewerModel(model string) error {
	if strings.TrimSpace(model) == "" {
		return fmt.Errorf("no reviewer model is set")
	}
	if modelFamily(model) == "" {
		return fmt.Errorf("%q is not allowed as a reviewer model: only Sonnet or Haiku, never Opus", model)
	}
	return nil
}

// doers are the sessions that may not review a list: those that hold or held
// the work and those that wrote or changed the list.
func doers(l *List) []string {
	out := union(l.Holders, l.FormerHolders)
	for _, e := range l.History {
		if e.By.SessionID != "" && (e.Action == ActionDraft || e.Action == ActionRevise || e.Action == ActionAskWords) {
			out = union(out, []string{e.By.SessionID})
		}
	}
	slices.Sort(out)
	return out
}

func notIndependent(run ReviewRun, who []string) string {
	for _, s := range []string{run.SessionID, run.ParentSessionID} {
		if s != "" && slices.Contains(who, s) {
			return "the reviewer is not independent: it, or the session that started it, worked on this request"
		}
	}
	return ""
}

// checkRun says why a run's answers cannot be used, or "".
func checkRun(run ReviewRun, who []string) string {
	if run.ID == "" {
		return "the reviewer run has no id, so datawatch cannot show that it started it"
	}
	if why := notIndependent(run, who); why != "" {
		return why
	}
	if err := ValidateReviewerModel(run.Model); err != nil {
		return "the reviewer run's model cannot be used: " + err.Error()
	}
	return ""
}

// unavailable says why a wired reviewer or drafter cannot be used, or "".
func unavailable(r any) string {
	if a, ok := r.(Availability); ok {
		return a.Unavailable()
	}
	return ""
}

const missingMaterial = "the reviewer's input is cut or missing"

// material is what datawatch hands the reviewer: the files the work changed,
// the difference from the starting version and the output of datawatch's own
// checks. why is set when it cannot be handed over whole.
func (e *evaluator) material(ctx context.Context, l *List, sub Subject) (out []Source, why string) {
	missing := func(format string, a ...any) ([]Source, string) {
		return nil, missingMaterial + ": " + fmt.Sprintf(format, a...)
	}
	from, ok := l.StartSubjects[""]
	if !ok {
		return missing("the version the work started from was not recorded when the list was fixed")
	}
	d, ok := e.repo.(Differ)
	if !ok {
		return missing("datawatch cannot list what the work changed")
	}
	files, diff, err := d.Changes(ctx, from, sub, maxMaterial)
	if err != nil {
		return missing("the change could not be read whole: %v", err)
	}
	if len(files) == 0 {
		return missing("the work shows no change from the starting version")
	}
	size := len(diff)
	for _, f := range files {
		if f.Deleted {
			continue
		}
		if !utf8.Valid(f.Content) || bytes.IndexByte(f.Content, 0) >= 0 {
			return missing("%q is not text", f.Path)
		}
		size += len(f.Content)
		out = append(out, Source{ID: citeWork + f.Path, Text: string(f.Content)})
	}
	if size > maxMaterial {
		return missing("the change is %d bytes, more than the %d a reviewer is shown whole", size, maxMaterial)
	}
	out = append(out, Source{ID: citeSource + "diff", Text: diff})
	for _, it := range l.Items {
		if st := l.State[it.ID]; st != nil && it.deterministic() {
			for _, ev := range st.Result.Evidence {
				if ev.Output != "" {
					out = append(out, Source{ID: citeSource + "check:" + it.ID, Text: ev.Output})
				}
			}
		}
	}
	return out, ""
}

func savedSources(material []Source) map[string]string {
	out := map[string]string{}
	for _, s := range material {
		if id, ok := strings.CutPrefix(s.ID, citeSource); ok {
			out[id] = s.Text
		}
	}
	return out
}

// replyFault says why a run's reply cannot be used at all. It has to answer
// every item asked, once, and nothing else.
func replyFault(asked []Item, replies []ReviewReply) string {
	want := map[string]bool{}
	for _, it := range asked {
		want[it.ID] = true
	}
	for _, r := range replies {
		if !want[r.ItemID] {
			return fmt.Sprintf("the reviewer did not answer every item once and nothing else (%q)", r.ItemID)
		}
		delete(want, r.ItemID)
		if r.Value != ResultMet && r.Value != ResultNotMet && r.Value != ResultCannotTell {
			return "the reviewer's reply could not be read"
		}
	}
	if len(want) > 0 {
		return "the reviewer did not answer every item"
	}
	return ""
}

// judge makes one run for every judged item that has no stored verdict yet.
// What it finds is left in e.batched and, when it is a judgement, in the
// verdict store.
func (e *evaluator) judge(ctx context.Context, l *List, rr RunReviewer) {
	if unavailable(rr) != "" {
		return
	}
	settings := rr.Settings()
	var asked []Item
	var sub Subject
	keys := map[string]string{}
	for _, it := range l.Items {
		if base, _ := it.methodBase(); base != MethodReview {
			continue
		}
		s, err := e.subjectFor(ctx, l, it)
		if err != nil {
			continue
		}
		key := verdictKey(it, s.Commit, settings)
		if _, ok := e.verdicts[key]; ok {
			continue
		}
		if _, ok := e.cached(l.state(it.ID), key); ok {
			continue
		}
		asked, keys[it.ID], sub = append(asked, it), key, s
	}
	if len(asked) == 0 {
		return
	}
	if _, _, held := rr.Held(); held {
		return
	}
	e.batched = map[string]Result{}
	material, why := e.material(ctx, l, sub)
	if why != "" {
		// No run: the answer could only be cannot tell.
		for _, it := range asked {
			r := cannot("%s", why)
			r.Subject = sub.Commit
			e.batched[it.ID] = r
		}
		return
	}
	who := doers(l)
	reply, err := rr.ReviewItems(ctx, JudgeRequest{RequestID: l.RequestID, Ask: askFullText(l.Ask), Items: asked, Subject: sub, Material: material, Doers: who})
	var fault string
	switch {
	case err != nil:
		fault = "the reviewer run failed: " + err.Error()
	case rr.Settings() != settings:
		fault = "the reviewer settings changed while it ran"
	default:
		if fault = checkRun(reply.Run, who); fault == "" {
			fault = replyFault(asked, reply.Items)
		}
	}
	if fault != "" {
		for _, it := range asked {
			r := infra("%s", fault)
			r.Subject = sub.Commit
			e.store(l.state(it.ID), keys[it.ID], r)
			e.batched[it.ID] = r
		}
		return
	}
	saved := savedSources(material)
	byID := map[string]Item{}
	for _, it := range asked {
		byID[it.ID] = it
	}
	for _, one := range reply.Items {
		one.InputCut = one.InputCut || reply.InputCut
		one = e.checkReply(ctx, one, sub, saved)
		run := reply.Run
		e.verdicts[keys[one.ItemID]] = Verdict{TextHash: verdictTextHash(byID[one.ItemID]), Subject: sub.Commit, Settings: settings,
			Value: one.Value, Reason: one.Reason, Evidence: one.Evidence, Run: &run, At: e.now()}
	}
	// Read back only after all are stored, so a disagreement among them shows.
	for _, it := range asked {
		e.batched[it.ID] = e.fromVerdict(e.verdicts[keys[it.ID]], keys[it.ID])
	}
}
