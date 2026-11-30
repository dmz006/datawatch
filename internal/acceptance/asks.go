package acceptance

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var (
	askBullet      = regexp.MustCompile(`^\s*(?:[-*•]|\(?\d{1,3}[.)]|\(?[a-zA-Z][)])\s+`)
	askSentenceEnd = regexp.MustCompile(`[.!?;]+(\s+|$)`)
	askHeading     = regexp.MustCompile(`^#{1,6}\s+`)
)

// AskSentences splits an ask into the statements a list has to cover. It errs
// toward too many: an extra open item can be removed with a recorded change,
// while a missed ask would let a request read done.
func AskSentences(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(askBullet.ReplaceAllString(line, ""))
		// A heading's mark is dropped and its words are kept. Headings and
		// lines ending in ':' often carry the ask itself.
		line = askHeading.ReplaceAllString(line, "")
		for _, s := range askSentenceEnd.Split(line, -1) {
			s = strings.TrimSpace(s)
			if !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
				continue
			}
			if n := normalizeAsk(s); !seen[n] {
				seen[n] = true
				out = append(out, s)
			}
		}
	}
	return out
}

// normalizeAsk keeps letters, digits and the signs that change what a sentence
// asks, lower case, single spaced. "> 5" and "< 5" stay different.
func normalizeAsk(s string) string {
	runes := []rune(strings.ToLower(s))
	var out []string
	var word []rune
	flush := func() {
		if len(word) > 0 {
			out = append(out, string(word))
			word = word[:0]
		}
	}
	for i, r := range runes {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r):
			word = append(word, r)
		case meaningfulSign(runes, i):
			flush()
			out = append(out, string(r))
		default:
			flush()
		}
	}
	flush()
	return strings.Join(out, " ")
}

// meaningfulSign reports whether the sign at i is part of what is asked:
// mathematical and money signs, "%", the "!" of "!=" and a minus before a
// number. Other punctuation only separates words.
func meaningfulSign(r []rune, i int) bool {
	switch c := r[i]; {
	case unicode.In(c, unicode.Sm, unicode.Sc), c == '%':
		return true
	case c == '!':
		return i+1 < len(r) && r[i+1] == '='
	case c == '-':
		return i+1 < len(r) && unicode.IsDigit(r[i+1]) && (i == 0 || unicode.IsSpace(r[i-1]) || r[i-1] == '(')
	}
	return false
}

// covers reports whether an item's quoted words contain the whole sentence.
// Quoting only part of a sentence does not cover it.
func covers(from, sentence string) bool {
	f, s := normalizeAsk(from), normalizeAsk(sentence)
	return s != "" && strings.Contains(" "+f+" ", " "+s+" ")
}

// askFullText is the ask with every later addition.
func askFullText(a Ask) string {
	parts := []string{a.Text}
	for _, ad := range a.Additions {
		parts = append(parts, ad.Text)
	}
	return strings.Join(parts, "\n")
}

func askHash(a Ask) string {
	texts := []string{a.Text}
	for _, ad := range a.Additions {
		texts = append(texts, ad.Text)
	}
	return hashOf(texts)
}

// askItemID is stable for a sentence, so the same unmapped words keep their id.
func askItemID(sentence string) string { return "ask-" + hashOf(normalizeAsk(sentence))[:10] }

// textToCover is the text whose sentences each need an item. A message to
// deliver is not a list of asks; words added to it later are.
func (l *List) textToCover() string {
	if l.Kind != KindDelivery {
		return askFullText(l.Ask)
	}
	var later []string
	for _, ad := range l.Ask.Additions {
		later = append(later, ad.Text)
	}
	return strings.Join(later, "\n")
}

// askSentencesQuoted returns the sentences of the ask that from quotes words
// of, as the ask has them. Words that are not in the ask give nothing.
func askSentencesQuoted(a Ask, from string) []string {
	parts := AskSentences(from)
	var out []string
	for _, s := range AskSentences(askFullText(a)) {
		if slices.ContainsFunc(parts, func(p string) bool { return covers(s, p) || covers(p, s) }) {
			out = append(out, s)
		}
	}
	return out
}

// unmappedAsks returns the sentences of text that no item other than the
// automatic ones covers.
func unmappedAsks(text string, items []Item) []string {
	var out []string
	for _, s := range AskSentences(text) {
		mapped := false
		for _, it := range items {
			if it.Source != SourceAsk && it.Source != SourceDefault && covers(it.From, s) {
				mapped = true
				break
			}
		}
		if !mapped {
			out = append(out, s)
		}
	}
	return out
}

// syncAskItems makes every unmapped ask sentence an open item. With prune it
// also drops automatic items whose sentence another item now covers; that is
// only done before freeze, while edits are free.
func syncAskItems(l *List, prune bool) {
	want := map[string]string{}
	for _, s := range unmappedAsks(l.textToCover(), l.Items) {
		want[askItemID(s)] = s
	}
	kept := l.Items[:0:0]
	have := map[string]bool{}
	for _, it := range l.Items {
		if it.Source == SourceAsk {
			base := strings.TrimSuffix(it.ID, "-open")
			if _, ok := want[base]; ok {
				have[base] = true
			} else if prune {
				delete(l.State, it.ID)
				continue
			}
		}
		kept = append(kept, it)
	}
	l.Items = kept
	for _, s := range AskSentences(l.textToCover()) {
		id := askItemID(s)
		if _, ok := want[id]; ok && !have[id] {
			key := id
			if _, taken := l.item(id); taken != nil {
				// An edited item kept the id but no longer quotes the sentence.
				id = key + "-open"
			}
			l.Items = append(l.Items, Item{ID: id, Statement: s, From: s, Source: SourceAsk, Method: MethodConfirm, Checker: "operator"})
		}
	}
}

// extraAnswerWords returns what an answer says beyond the option it chose, or
// "" when it only names the option.
func extraAnswerWords(option, answer string) string {
	o, a := normalizeAsk(option), normalizeAsk(answer)
	if a == "" || a == o {
		return ""
	}
	trimmed := strings.TrimSpace(answer)
	if opt := strings.TrimSpace(option); opt != "" && len(trimmed) > len(opt) && strings.EqualFold(trimmed[:len(opt)], opt) {
		next := []rune(trimmed[len(opt):])[0]
		if !unicode.IsLetter(next) && !unicode.IsDigit(next) {
			trimmed = strings.TrimLeft(trimmed[len(opt):], " ,.;:)-")
		}
	}
	return trimmed
}
