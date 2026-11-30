// Rule 10: a reviewer's "met" counts only when datawatch itself finds every
// quote at the place the reviewer cites.
//
// This shows that the quoted words are there. It does not show that they are
// relevant to the item, and it cannot tell whether text in the work told the
// reviewer what to answer.

package acceptance

import (
	"context"
	"fmt"
	"strings"
	"unicode"
)

const (
	// citeWork cites a file of the work at the judged version; citeSource a
	// text datawatch saved and handed to the reviewer.
	citeWork   = "work:"
	citeSource = "source:"

	// minQuoteChars is the fewest non-space characters a quote needs; a lone
	// brace is found everywhere and shows nothing.
	minQuoteChars = 8
	maxQuoteBytes = 2000
)

const noOpenEvidence = "the reviewer said met without evidence datawatch can open"

// substantial says why a quote is too little or too much to check, or "".
func substantial(quote string) string {
	n, wordy := 0, false
	for _, r := range quote {
		if !unicode.IsSpace(r) {
			n++
		}
		wordy = wordy || unicode.IsLetter(r) || unicode.IsDigit(r)
	}
	switch {
	case n == 0:
		return "there is no quote"
	case n < minQuoteChars || !wordy:
		return fmt.Sprintf("the quote is too short to show anything (at least %d characters with a letter or digit)", minQuoteChars)
	case len(quote) > maxQuoteBytes:
		return fmt.Sprintf("the quote is longer than %d bytes", maxQuoteBytes)
	}
	return ""
}

// quoteAt reports whether quote stands in text starting on the given line,
// counted from 1. Leading and trailing space of each line is ignored. A quote
// of several lines has to run on without a gap: only its first and last line
// may be part of a line.
func quoteAt(text string, line int, quote string) bool {
	lines := strings.Split(text, "\n")
	want := strings.Split(strings.Trim(quote, "\r\n"), "\n")
	if line < 1 || line-1+len(want) > len(lines) {
		return false
	}
	for i, w := range want {
		w, have := strings.TrimSpace(w), strings.TrimSpace(lines[line-1+i])
		var ok bool
		switch {
		case len(want) == 1:
			ok = strings.Contains(have, w)
		case i == 0:
			ok = w != "" && strings.HasSuffix(have, w)
		case i == len(want)-1:
			ok = w != "" && strings.HasPrefix(have, w)
		default:
			ok = have == w
		}
		if !ok {
			return false
		}
	}
	return true
}

// openCitation reads the cited place itself: the file at the judged version,
// or datawatch's own saved copy of a source.
func (e *evaluator) openCitation(ctx context.Context, place string, sub Subject, saved map[string]string) (string, error) {
	if file, ok := strings.CutPrefix(place, citeWork); ok {
		data, found, err := e.repo.ReadFile(ctx, sub, file)
		switch {
		case err != nil:
			return "", fmt.Errorf("%q could not be read: %w", file, err)
		case !found:
			return "", fmt.Errorf("the judged version has no file %q", file)
		}
		return string(data), nil
	}
	if id, ok := strings.CutPrefix(place, citeSource); ok {
		if text, ok := saved[id]; ok {
			return text, nil
		}
		return "", fmt.Errorf("datawatch saved no source %q", id)
	}
	return "", fmt.Errorf("%q is not a place datawatch can open (use %s<path> or %s<id>)", place, citeWork, citeSource)
}

// verifyCitations checks every citation of a "met". One that cannot be opened
// or does not hold the quote fails them all: a reply with an invented quote is
// not trusted in part. It returns datawatch's own record of the evidence, or
// why the "met" does not count.
func (e *evaluator) verifyCitations(ctx context.Context, cited []Evidence, sub Subject, saved map[string]string) ([]Evidence, string) {
	if len(cited) == 0 {
		return nil, noOpenEvidence
	}
	out := make([]Evidence, 0, len(cited))
	for _, c := range cited {
		why := substantial(c.Quote)
		var text string
		if why == "" {
			var err error
			if text, err = e.openCitation(ctx, c.Cite, sub, saved); err != nil {
				why = err.Error()
			} else if !quoteAt(text, c.Line, c.Quote) {
				why = fmt.Sprintf("the quote is not at %s line %d", c.Cite, c.Line)
			}
		}
		if why != "" {
			return nil, noOpenEvidence + ": " + why
		}
		out = append(out, Evidence{Origin: OriginReviewer, What: fmt.Sprintf("datawatch found the quote at %s line %d", c.Cite, c.Line),
			Cite: c.Cite, Line: c.Line, Quote: c.Quote, Hash: hashOf(text), Subject: sub.Commit, At: e.now()})
	}
	return out, ""
}

const cutInput = "the reviewer's input was cut or missing, so it could not judge the whole subject"

// checkReply applies rule 10 to one answer.
func (e *evaluator) checkReply(ctx context.Context, reply ReviewReply, sub Subject, saved map[string]string) ReviewReply {
	if reply.InputCut {
		reply.Value, reply.Reason, reply.Evidence = ResultCannotTell, cutInput, nil
		return reply
	}
	if reply.Value == ResultMet {
		checked, why := e.verifyCitations(ctx, reply.Evidence, sub, saved)
		if why != "" {
			reply.Value, reply.Reason = ResultCannotTell, why
		}
		reply.Evidence = checked
	}
	return reply
}

// quoted reports whether every piece of evidence is a quote datawatch checked.
func quoted(ev []Evidence) bool {
	for _, x := range ev {
		if x.Cite == "" || x.Quote == "" {
			return false
		}
	}
	return len(ev) > 0
}
