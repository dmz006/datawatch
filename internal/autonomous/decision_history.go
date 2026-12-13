package autonomous

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
)

const (
	decisionHistorySuffix = ".decisions.jsonl"
	decisionHistoryChunk  = 4 << 10
)

// settleDecisionsLocked trims p's decision log only after the entries it drops
// are in the history file. On error p and the stored window are unchanged.
func (s *Store) settleDecisionsLocked(p *PRD) error {
	if s.rec.active && len(p.Decisions) >= maxDecisionsPerPRD {
		drop, err := droppedDecisions(s.rec.decWindow[p.ID], p.Decisions)
		if err == nil {
			err = s.appendDecisionHistory(p.ID, drop)
		}
		if err != nil {
			return fmt.Errorf("decision history of %s: %w", p.ID, err)
		}
	}
	// Assigned only on a cut: task saves reach here, and readers hold p unlocked.
	if len(p.Decisions) > maxDecisionsPerPRD {
		p.Decisions = trimDecisions(p.Decisions)
	}
	if s.rec.active {
		s.rec.decWindow[p.ID] = append([]Decision(nil), p.Decisions...)
	}
	return nil
}

// droppedDecisions lists, oldest first, what leaves the record: entries of the
// last window already cut from cur in memory, then cur's own excess.
func droppedDecisions(window, cur []Decision) ([][]byte, error) {
	held := map[string]int{}
	lines := make([][]byte, len(cur))
	for i := range cur {
		b, err := json.Marshal(cur[i])
		if err != nil {
			return nil, err
		}
		lines[i] = b
		held[string(b)]++
	}
	var out [][]byte
	for i := range window {
		b, err := json.Marshal(window[i])
		if err != nil {
			return nil, err
		}
		if held[string(b)] > 0 {
			held[string(b)]--
			continue
		}
		out = append(out, b)
	}
	if excess := len(cur) - maxDecisionsPerPRD; excess > 0 {
		out = append(out, lines[:excess]...)
	}
	return out, nil
}

func (s *Store) appendDecisionHistory(id string, lines [][]byte) error {
	if len(lines) == 0 {
		return nil
	}
	path, err := containedElement(s.recordsDir(), recordName(id)+decisionHistorySuffix)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.recordsDir(), 0o755); err != nil {
		return err
	}
	last, open, err := historyTail(path)
	if err != nil {
		return err
	}
	// A crash between this append and the record write cuts the same entries again.
	for i := range lines {
		if bytes.Equal(lines[i], last) {
			lines = lines[i+1:]
			break
		}
	}
	if len(lines) == 0 {
		return nil
	}
	var chunk []byte
	if open {
		chunk = append(chunk, '\n')
	}
	for _, l := range lines {
		chunk = append(append(chunk, l...), '\n')
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(chunk); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// historyTail returns the last line and whether its newline is missing. It
// reads from the end, so a save costs the same however long the history is.
func historyTail(path string) (last []byte, open bool, err error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer f.Close() //nolint:errcheck
	fi, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	var tail []byte
	for off := fi.Size(); off > 0; {
		n := min(off, decisionHistoryChunk)
		off -= n
		buf := make([]byte, n)
		if _, err := f.ReadAt(buf, off); err != nil {
			return nil, false, err
		}
		tail = append(buf, tail...)
		if bytes.IndexByte(bytes.TrimSuffix(tail, []byte("\n")), '\n') >= 0 {
			break
		}
	}
	if len(tail) == 0 {
		return nil, false, nil
	}
	line := bytes.TrimSuffix(tail, []byte("\n"))
	open = len(line) == len(tail)
	return line[bytes.LastIndexByte(line, '\n')+1:], open, nil
}
