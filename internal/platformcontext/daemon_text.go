// The exact form of StripDaemonSections, for decisions where being wrong lets
// a change through: the protected-paths check and the pre-merge cleanup.
//
// StripDaemonSections finds sections by their markers and headings alone, so
// whatever anyone puts there is removed with them. The functions here remove a
// block only when its lines are exactly a text the daemon writes. Everything
// else, including text between daemon markers, under a daemon heading or after
// a marker that is never closed, stays in the content and is compared like any
// other line.
package platformcontext

import "strings"

// SameBesidesDaemonText reports whether cur equals base once the text the
// daemon is known to write is set aside on both sides (blank-line differences
// are ignored, as in StripDaemonSections). written lists those texts, each one
// a whole block; the platform context block is always among them.
func SameBesidesDaemonText(cur, base string, written []string) bool {
	curLines := removeWrittenBlocks(strings.Split(cur, "\n"), written)
	baseLines := removeWrittenBlocks(strings.Split(base, "\n"), written)
	return normalizeBlankLines(joinLines(curLines)) == normalizeBlankLines(joinLines(baseLines))
}

// RemoveDaemonText returns content without the blocks that are exactly a text
// from written (or the platform context block), blank lines normalised as in
// StripDaemonSections. removed is false, and content is returned unchanged,
// when there is no such block.
func RemoveDaemonText(content string, written []string) (rest string, removed bool) {
	lines := strings.Split(content, "\n")
	kept := removeWrittenBlocks(lines, written)
	if len(kept) == len(lines) {
		return content, false
	}
	return normalizeBlankLines(joinLines(kept)), true
}

// ComparableDaemonText returns content without the blocks that are exactly a
// text from written, blank lines normalised, for comparing a file with itself
// at another time.
func ComparableDaemonText(content string, written []string) string {
	lines := removeWrittenBlocks(strings.Split(content, "\n"), written)
	return normalizeBlankLines(joinLines(lines))
}

// removeWrittenBlocks removes every run of whole lines equal to one of the
// written blocks.
func removeWrittenBlocks(lines, written []string) []string {
	kept := lines
	all := append([]string{block(PlatformContext, PlatformContextVersion)}, written...)
	for _, w := range all {
		want := strings.Split(strings.Trim(w, "\n"), "\n")
		if strings.TrimSpace(want[0]) == "" {
			continue
		}
		for i := 0; i+len(want) <= len(kept); {
			if !sameLines(kept[i:i+len(want)], want) {
				i++
				continue
			}
			kept = appendRange(kept, i, i+len(want))
		}
	}
	return kept
}

func sameLines(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if trimCR(a[i]) != trimCR(b[i]) {
			return false
		}
	}
	return true
}

// Block returns the marked platform context block holding body.
func Block(body string, version int) string { return block(body, version) }
