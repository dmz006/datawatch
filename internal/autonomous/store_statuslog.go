package autonomous

import (
	"encoding/json"
	"log"
	"slices"
	"strings"

	"github.com/dmz006/datawatch/internal/statuslog"
)

type historyKey struct {
	level statuslog.Level
	id    string
}

type historyObject struct {
	historyKey
	title     string
	parents   []statuslog.Parent
	value     string
	sessionID string
	attempt   int
}

func (o historyObject) entry(t statuslog.Type) statuslog.Entry {
	return statuslog.Entry{Type: t, Level: o.level, ObjectID: o.id, Title: o.title,
		Parents: o.parents, SessionID: o.sessionID, Attempt: o.attempt}
}

// Titles are made valid text because the log refuses an entry that is not.
func historyObjects(p *PRD) []historyObject {
	title := strings.ToValidUTF8(p.Title, "�")
	out := []historyObject{{historyKey: historyKey{statuslog.LevelAutomaton, p.ID}, title: title, value: string(p.Status)}}
	above := []statuslog.Parent{{Level: statuslog.LevelAutomaton, ID: p.ID, Title: title}}
	for i := range p.Story {
		st := &p.Story[i]
		stTitle := strings.ToValidUTF8(st.Title, "�")
		under := above
		if st.ID != "" {
			out = append(out, historyObject{historyKey: historyKey{statuslog.LevelStory, st.ID}, title: stTitle, parents: above, value: string(st.Status)})
			under = append(slices.Clip(above), statuslog.Parent{Level: statuslog.LevelStory, ID: st.ID, Title: stTitle})
		}
		for j := range st.Tasks {
			t := &st.Tasks[j]
			if t.ID == "" {
				continue
			}
			out = append(out, historyObject{historyKey: historyKey{statuslog.LevelTask, t.ID}, title: strings.ToValidUTF8(t.Title, "�"),
				parents: under, value: string(t.Status), sessionID: t.SessionID, attempt: t.AttemptsTotal})
		}
	}
	return out
}

// Records already held get no entry until they differ from the value the log last wrote.
func (s *Store) SetStatusLog(l *statuslog.Log) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.statusLog, s.logged = l, nil
	if l == nil {
		return
	}
	s.logged = map[string]map[historyKey]historyObject{}
	for id, p := range s.prds {
		seen := map[historyKey]historyObject{}
		for _, o := range historyObjects(p) {
			// A stop between a record write and its entry leaves the log behind.
			e, ok, err := l.Last(o.level, o.id)
			if err != nil {
				log.Printf("[autonomous] status history: %v", err)
			} else if ok {
				o.value = e.NewValue
			}
			seen[o.historyKey] = o
		}
		s.logged[id] = seen
	}
}

// Runs after the record is on disk, so a history failure never loses the change.
func (s *Store) recordHistoryLocked(p *PRD) {
	if s.statusLog == nil || p.ID == "" {
		return
	}
	seen := s.logged[p.ID]
	if seen == nil {
		seen = map[historyKey]historyObject{}
		s.logged[p.ID] = seen
	}
	present := map[historyKey]bool{}
	for _, o := range historyObjects(p) {
		present[o.historyKey] = true
		old, known := seen[o.historyKey]
		if known && old.value == o.value {
			seen[o.historyKey] = o
			continue
		}
		e := o.entry(statuslog.TypeCreated)
		if known {
			e.Type, e.OldValue = statuslog.TypeStatus, old.value
		}
		e.NewValue = o.value
		if !s.appendHistoryLocked(e) {
			return // the next save of this Automaton tries again
		}
		seen[o.historyKey] = o
	}
	s.recordRemovedLocked(p.ID, present)
}

func (s *Store) recordRemovedLocked(prdID string, present map[historyKey]bool) {
	if s.statusLog == nil {
		return
	}
	seen := s.logged[prdID]
	var gone []historyKey
	for k := range seen {
		if !present[k] {
			gone = append(gone, k)
		}
	}
	slices.SortFunc(gone, func(a, b historyKey) int {
		return strings.Compare(string(a.level)+"/"+a.id, string(b.level)+"/"+b.id)
	})
	for _, k := range gone {
		o := seen[k]
		e := o.entry(statuslog.TypeRemoved)
		e.OldValue = o.value
		if !s.appendHistoryLocked(e) {
			return
		}
		delete(seen, k)
	}
	if len(seen) == 0 {
		delete(s.logged, prdID)
	}
}

func (s *Store) appendHistoryLocked(e statuslog.Entry) bool {
	if _, err := s.statusLog.Append(e); err != nil {
		log.Printf("[autonomous] status history: %v", err)
		return false
	}
	return true
}

// priorityDetail is the detail of an order entry for a priority change; the
// numbers are written even at 0, where an omitted field would read as no move.
type priorityDetail struct {
	List string `json:"list"`
	Old  int    `json:"old"`
	New  int    `json:"new"`
}

// A failed write is logged and never undoes the change that was already saved.
func (s *Store) recordPriorityChange(prdID, title, actor string, oldN, newN int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.statusLog == nil || oldN == newN {
		return
	}
	d, err := json.Marshal(priorityDetail{List: "priority", Old: oldN, New: newN})
	if err != nil {
		return
	}
	s.appendHistoryLocked(statuslog.Entry{Type: statuslog.TypeOrder, Level: statuslog.LevelAutomaton,
		ObjectID: prdID, Title: strings.ToValidUTF8(title, "�"), Actor: actor, Detail: d})
}
