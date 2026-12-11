package statusmodel

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Detail is the status_detail block: the same shape on every surface.
type Detail struct {
	Code       string `json:"code"`
	Kind       Kind   `json:"kind"`
	WordingKey string `json:"wording_key"`
	Text       string `json:"text"`
	// A surface in another language fills the wording key's placeholders from these.
	Values         map[string]string `json:"values,omitempty"`
	ParentLine     []LinePart        `json:"parent_line,omitempty"`
	Path           string            `json:"path,omitempty"`
	Step           string            `json:"step,omitempty"`
	Fork           string            `json:"fork,omitempty"`
	Links          []string          `json:"links,omitempty"`
	AllowedActions []string          `json:"allowed_actions,omitempty"`
}

// The parts of a parent line, in the order they are shown.
const (
	LineOwn     = "own"
	LineAction  = "action"
	LineProblem = "problem"
	LineWhy     = "why"
)

// LinePart carries a count, not a phrase, so each language words "and more" itself.
type LinePart struct {
	Part       string            `json:"part"`
	Code       string            `json:"code"`
	WordingKey string            `json:"wording_key"`
	Text       string            `json:"text"`
	Values     map[string]string `json:"values,omitempty"`
	Count      int               `json:"count"`
}

type Words struct {
	Activity, Last, Next, Reason, WayOut, Who, Delivered, What string
}

type Facts struct {
	Status string
	// A stored wait reason of no known cause is a CauseWait with an empty value,
	// so that it reads cannot tell rather than being dropped.
	Causes []Cause
	Words  Words

	Path, Step, Fork string
	Links            []string
	AllowedActions   []string
	// Parts are the blocks of the records under this one.
	Parts []Detail
}

type AutomatonFacts struct {
	Facts
	// Set only where a start check holds unplanned work: Held must not be shown
	// while the work can still start.
	Unplanned bool
	// Old is set for a record that ended before proof was recorded.
	Old *OldRecord
}

type OldRecord struct {
	// Researched is the Automaton code research established, or empty.
	Researched  string
	ProofPassed bool
}

// StoryFacts take the Automaton's block so that no caller can claim delivery.
type StoryFacts struct {
	Facts
	Automaton Detail
}

// TaskFacts take the Automaton's block for the same reason as StoryFacts.
type TaskFacts struct {
	Facts
	Automaton Detail
}

// ResolveAutomaton reads no store or file, so every surface words the same facts alike.
func ResolveAutomaton(f AutomatonFacts) Detail {
	status := f.Status
	// The legacy value takes no row with a cause.
	if status == "active" {
		status = "running"
	}
	causes := f.Causes
	if o := f.Old; o != nil && !slices.Contains(causes, fact(FactUnreadable)) {
		// Research may claim a completion; only the proof check can grant it.
		if o.Researched != "" && (o.ProofPassed || !strings.HasPrefix(o.Researched, "completed")) {
			row, ok := rowByCode(LevelAutomaton, o.Researched)
			if !ok {
				return unknown(LevelAutomaton, f.Facts, "researched status "+o.Researched)
			}
			return block(row, f.Facts)
		}
		if status == "completed" && !o.ProofPassed {
			causes = append(slices.Clone(causes), fact(FactNoProof))
		}
	}
	d := resolve(LevelAutomaton, status, causes, f.Facts)
	if f.Unplanned && d.Code != codeCannotTell && slices.Contains(notStarted, status) {
		row, _ := rowFor(LevelAutomaton, NoEngineValue, fact(FactUnplanned))
		d = block(row, f.Facts)
	}
	d.ParentLine = parentLine(d, f.Parts)
	return d
}

func ResolveStory(f StoryFacts) Detail { return resolveWork(LevelStory, f.Facts, f.Automaton) }

func ResolveTask(f TaskFacts) Detail { return resolveWork(LevelTask, f.Facts, f.Automaton) }

// notStarted are the Automaton values a hold on unplanned work can still stop.
var notStarted = []string{"draft", "needs_review", "approved", "revisions_asked"}

const codeCannotTell = "cannot_tell"

func resolveWork(level Level, f Facts, automaton Detail) Detail {
	// Both facts follow from the Automaton, so a caller's own claim is dropped.
	causes := slices.DeleteFunc(slices.Clone(f.Causes), func(c Cause) bool {
		return c == fact(FactDeliveryRecorded) || c == fact(FactBuiltAwaitingProof)
	})
	if f.Status == "completed" {
		switch automaton.Code {
		case "completed", "completed_branch_kept":
			causes = append(causes, fact(FactDeliveryRecorded))
		case "closed_before_proof":
			causes = append(causes, fact(FactNoProof))
		case "built_awaiting_proof", "completed_awaiting_merge":
			causes = append(causes, fact(FactBuiltAwaitingProof))
		}
	}
	d := resolve(level, f.Status, causes, f)
	d.ParentLine = parentLine(d, f.Parts)
	return d
}

func resolve(level Level, status string, causes []Cause, f Facts) Detail {
	if slices.Contains(causes, fact(FactUnreadable)) {
		return unknown(level, f, "the stored facts could not be read")
	}
	if _, ok := rowFor(level, status, Cause{}); !ok {
		return unknown(level, f, "stored status \""+status+"\" is not known")
	}
	// An unknown value must not be skipped: the value's own row may say completed.
	for _, c := range causes {
		if c.Set != CauseFact && c.Set != CauseWait && !slices.ContainsFunc(table, func(e Entry) bool {
			return e.Level == level && e.Cause == c
		}) {
			return unknown(level, f, "stored "+string(c.Set)+" value \""+c.Value+"\" is not known")
		}
	}
	if slices.Contains(causes, fact(FactUsedRedoneResult)) && (status == "completed" || status == "built_awaiting_proof") {
		row, _ := rowFor(level, NoEngineValue, fact(FactUsedRedoneResult))
		return block(row, f)
	}
	ordered := slices.Clone(causes)
	slices.SortStableFunc(ordered, func(a, b Cause) int { return rank(a) - rank(b) })
	for _, c := range ordered {
		if row, ok := rowFor(level, status, c); ok {
			return block(row, f)
		}
		if c == fact(FactBuiltAwaitingProof) {
			if row, ok := rowFor(level, NoEngineValue, c); ok {
				return block(row, f)
			}
		}
		// On a decision wait the stored reason is the gate's own sentence.
		if c.Set == CauseWait && status != "waiting_decision" {
			return unknown(level, f, "the stored wait reason is not known")
		}
	}
	row, _ := rowFor(level, status, Cause{})
	if row.Code == codeCannotTell {
		return unknown(level, f, "no stored cause says what is going on")
	}
	return block(row, f)
}

// rank orders causes where more than one could name a row, whatever order the
// reader found them in (see the Entry type).
func rank(c Cause) int {
	switch c {
	case fact(FactOperatorPause), fact(FactOperatorPauseInFlight), fact(FactResumeAwaitingSlot):
		return 0
	case fact(FactNoProof):
		return 1
	case laneFill("work_closed"):
		return 5
	case fact(FactDeliveryRecorded):
		return 6
	case fact(FactCheckPassed):
		return 7
	case fact(FactBuiltAwaitingProof):
		return 8
	}
	switch c.Set {
	case CauseLanding, CauseOutcome:
		return 2
	case CauseWait:
		return 3
	}
	return 4
}

func rowFor(level Level, engine string, cause Cause) (Entry, bool) {
	return firstRow(func(e Entry) bool { return e.Level == level && e.Engine == engine && e.Cause == cause })
}

func rowByCode(level Level, code string) (Entry, bool) {
	return firstRow(func(e Entry) bool { return e.Level == level && e.Code == code })
}

func firstRow(match func(Entry) bool) (Entry, bool) {
	i := slices.IndexFunc(table, match)
	if i < 0 {
		return Entry{}, false
	}
	return table[i], true
}

// unknown offers no action: a record that cannot be read is never safe to act on.
func unknown(level Level, f Facts, what string) Detail {
	row, _ := rowFor(level, NoEngineValue, fact(FactUnreadable))
	if f.Words.What == "" {
		f.Words.What = what
	}
	f.AllowedActions = nil
	return block(row, f)
}

func block(row Entry, f Facts) Detail {
	d := Detail{
		Code: row.Code, Kind: row.Kind, WordingKey: row.WordingKey,
		Path: f.Path, Step: f.Step, Fork: f.Fork,
		Links: slices.Clone(f.Links), AllowedActions: slices.Clone(f.AllowedActions),
	}
	d.Text, d.Values = fill(row.Text, f.Words)
	return d
}

func fill(text string, w Words) (string, map[string]string) {
	if w.Activity == "" {
		w.Activity = SoftwarePathActivity
	}
	// With nothing known to have been done, the line starts at what is awaited.
	if rest, cut := strings.CutPrefix(text, "{last}, "); cut && w.Last == "" {
		first, size := utf8.DecodeRuneInString(rest)
		text = string(unicode.ToUpper(first)) + rest[size:]
	}
	var values map[string]string
	var pairs []string
	for _, p := range [][2]string{
		{"activity", w.Activity}, {"last", w.Last}, {"next", w.Next}, {"reason", w.Reason},
		{"way_out", w.WayOut}, {"who", w.Who}, {"delivered", w.Delivered}, {"what", w.What},
	} {
		name, value := p[0], p[1]
		if !strings.Contains(text, "{"+name+"}") {
			continue
		}
		pairs = append(pairs, "{"+name+"}", value)
		if value != "" {
			if values == nil {
				values = map[string]string{}
			}
			values[name] = value
		}
	}
	// One pass, so a reason that itself holds a brace name is left as written.
	return strings.NewReplacer(pairs...).Replace(text), values
}

// parentLine summarises the records under one: action, problems, why. A stop of
// the parent's own comes first; an ended parent has nothing left to explain.
func parentLine(own Detail, parts []Detail) []LinePart {
	if own.Kind == KindEnded {
		return nil
	}
	var line []LinePart
	for _, group := range []struct {
		part string
		kind Kind
	}{{LineAction, KindDoing}, {LineProblem, KindStopped}, {LineWhy, KindWaiting}} {
		var first *LinePart
		for _, p := range parts {
			if p.Kind != group.kind {
				continue
			}
			if first == nil {
				first = linePart(group.part, p)
			}
			first.Count++
		}
		if first != nil {
			line = append(line, *first)
		}
	}
	if len(line) > 0 && own.Kind == KindStopped {
		first := linePart(LineOwn, own)
		first.Count = 1
		line = append([]LinePart{*first}, line...)
	}
	return line
}

func linePart(part string, d Detail) *LinePart {
	return &LinePart{Part: part, Code: d.Code, WordingKey: d.WordingKey, Text: d.Text, Values: d.Values}
}
