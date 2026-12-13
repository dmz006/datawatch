package autonomous

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
)

const (
	decisionHistorySuffix = ".decisions.jsonl"
	decisionHistoryChunk  = 4 << 10
	// How far back a just loaded record looks for lines already written: its
	// window, and as much again for what an interrupted save also appended.
	decisionHistoryTailLines = 2 * maxDecisionsPerPRD
)

// settleDecisionsLocked trims p's decision log only after the entries it drops
// are in the history file, and returns them. On error p is unchanged.
func (s *Store) settleDecisionsLocked(p *PRD) ([][]byte, error) {
	var cut [][]byte
	if s.rec.active && len(p.Decisions) >= maxDecisionsPerPRD {
		drop, kept, err := droppedDecisions(s.rec.decWindow[p.ID], p.Decisions)
		if err == nil {
			err = s.appendDecisionHistory(p.ID, drop, kept)
		}
		if err != nil {
			return nil, fmt.Errorf("decision history of %s: %w", p.ID, err)
		}
		cut = drop
	}
	// Assigned only on a cut: task saves reach here, and readers hold p unlocked.
	if len(p.Decisions) > maxDecisionsPerPRD {
		p.Decisions = trimDecisions(p.Decisions)
	}
	if s.rec.active {
		s.rec.decWindow[p.ID] = append([]Decision(nil), p.Decisions...)
	}
	return cut, nil
}

// unsettleDecisionsLocked undoes a settle whose record write failed: the cut
// entries are still the record's, and are in the history already.
func (s *Store) unsettleDecisionsLocked(id string, window []Decision, held bool, cut [][]byte) {
	if held {
		s.rec.decWindow[id] = window
	} else {
		delete(s.rec.decWindow, id)
	}
	if len(cut) > 0 {
		s.rec.decAhead[id] = append(cut, s.rec.decAhead[id]...)
	}
}

// droppedDecisions lists, oldest first, what leaves the record (entries of the
// last window already cut from cur, then cur's own excess) and what stays.
func droppedDecisions(window, cur []Decision) (drop, kept [][]byte, err error) {
	held := map[string]int{}
	lines := make([][]byte, len(cur))
	for i := range cur {
		b, err := json.Marshal(cur[i])
		if err != nil {
			return nil, nil, err
		}
		lines[i] = b
		held[string(b)]++
	}
	for i := range window {
		b, err := json.Marshal(window[i])
		if err != nil {
			return nil, nil, err
		}
		if held[string(b)] > 0 {
			held[string(b)]--
			continue
		}
		drop = append(drop, b)
	}
	excess := max(len(cur)-maxDecisionsPerPRD, 0)
	return append(drop, lines[:excess]...), lines[excess:], nil
}

func (s *Store) appendDecisionHistory(id string, drop, kept [][]byte) error {
	if len(drop) == 0 {
		return nil
	}
	path, err := containedElement(s.recordsDir(), recordName(id)+decisionHistorySuffix)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.recordsDir(), 0o755); err != nil {
		return err
	}
	ahead := s.rec.decAhead[id]
	if s.rec.decUnsure[id] {
		tail, err := historyTail(path, decisionHistoryTailLines)
		if err != nil {
			return err
		}
		ahead = writtenRun(tail, append(slices.Clone(drop), kept...))
	}
	// Matched by position, so two identical entries are still two.
	n := 0
	for n < len(drop) && n < len(ahead) && bytes.Equal(drop[n], ahead[n]) {
		n++
	}
	if err := appendLines(path, drop[n:]); err != nil {
		s.rec.decUnsure[id] = true
		return err
	}
	delete(s.rec.decUnsure, id)
	if n == len(drop) {
		s.rec.decAhead[id] = ahead[n:]
	} else {
		delete(s.rec.decAhead, id)
	}
	return nil
}

// writtenRun returns the longest start of seq that stands as one run in tail.
func writtenRun(tail, seq [][]byte) [][]byte {
	best := 0
	for i := range tail {
		n := 0
		for i+n < len(tail) && n < len(seq) && bytes.Equal(tail[i+n], seq[n]) {
			n++
		}
		best = max(best, n)
	}
	return seq[:best]
}

// appendLines appends and syncs. A half-written last line is ended first, so it
// stays alone on its line.
func appendLines(path string, lines [][]byte) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck
	var chunk []byte
	if len(lines) > 0 {
		fi, err := f.Stat()
		if err != nil {
			return err
		}
		last := []byte{'\n'}
		if fi.Size() > 0 {
			if _, err := f.ReadAt(last, fi.Size()-1); err != nil {
				return err
			}
		}
		if last[0] != '\n' {
			chunk = append(chunk, '\n')
		}
	}
	for _, l := range lines {
		chunk = append(append(chunk, l...), '\n')
	}
	if _, err := f.Write(chunk); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return f.Close()
}

// historyTail returns those of the last n lines that parse as an entry. It reads
// from the end, so the cost does not grow with the history.
func historyTail(path string, n int) ([][]byte, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	for size := int64(decisionHistoryChunk); ; size *= 2 {
		off := max(fi.Size()-size, 0)
		buf := make([]byte, fi.Size()-off)
		if _, err := f.ReadAt(buf, off); err != nil {
			return nil, err
		}
		lines := bytes.Split(bytes.TrimSuffix(buf, []byte("\n")), []byte("\n"))
		// The first line of a partial read may itself be partial.
		if off > 0 && len(lines) <= n {
			continue
		}
		lines = lines[max(len(lines)-n, 0):]
		return slices.DeleteFunc(lines, func(l []byte) bool { return json.Unmarshal(l, &Decision{}) != nil }), nil
	}
}
