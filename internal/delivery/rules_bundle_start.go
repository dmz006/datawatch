package delivery

import (
	"errors"
	"fmt"
	"time"
)

var ErrNoRulesStartMark = errors.New("rules: the start mark of the rule versions is missing or unreadable; nothing is created")

type RulesStartMark struct {
	At          time.Time         `json:"at"`
	Versions    map[string]string `json:"versions"`
	GivenAtMark map[string]string `json:"given_at_mark"`
}

type RulesStartStore interface {
	EnabledBefore() (bool, error)
	Load() (m RulesStartMark, found bool, err error)
	Save(m RulesStartMark) error
}

type RulesSessionVersion struct {
	SessionID string
	Started   time.Time
	Current   string
	Given     string
}

func RulesBaselines(store RulesStartStore, sessions []RulesSessionVersion, now time.Time) (map[string]string, error) {
	for _, s := range sessions {
		if s.SessionID == "" {
			return nil, errors.New("rules: a session id may not be empty")
		}
	}

	enabled, err := store.EnabledBefore()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoRulesStartMark, err)
	}
	mark, found, err := store.Load()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoRulesStartMark, err)
	}
	switch {
	case found && enabled:
		return rulesLaterBaselines(store, mark, sessions)
	case !found && !enabled:
		return rulesStartBaselines(store, sessions, now)
	default:
		return nil, ErrNoRulesStartMark
	}
}

func rulesStartBaselines(store RulesStartStore, sessions []RulesSessionVersion, now time.Time) (map[string]string, error) {
	mark := RulesStartMark{
		At:          now,
		Versions:    map[string]string{},
		GivenAtMark: map[string]string{},
	}
	result := make(map[string]string)
	for _, s := range sessions {
		if s.Current == "" {
			continue
		}
		mark.Versions[s.SessionID] = s.Current
		if s.Given != "" {
			mark.GivenAtMark[s.SessionID] = s.Given
		}
		result[s.SessionID] = s.Current
	}
	if err := store.Save(mark); err != nil {
		return nil, err
	}
	return result, nil
}

func rulesLaterBaselines(store RulesStartStore, mark RulesStartMark, sessions []RulesSessionVersion) (map[string]string, error) {
	versions := rulesCopyStringMap(mark.Versions)
	givenAtMark := rulesCopyStringMap(mark.GivenAtMark)
	result := make(map[string]string)
	changed := false

	for _, s := range sessions {
		if s.Current == "" {
			continue
		}
		marked, inMark := versions[s.SessionID]
		switch {
		case inMark:
			// a given that differs from the one on record at the mark is what this
			// session should be compared against; otherwise the marked version stands
			if s.Given != "" && s.Given != givenAtMark[s.SessionID] {
				result[s.SessionID] = s.Given
			} else {
				result[s.SessionID] = marked
			}
		case !s.Started.After(mark.At):
			// it was already running when the mark was taken; a zero time counts as this
			versions[s.SessionID] = s.Current
			if s.Given != "" {
				givenAtMark[s.SessionID] = s.Given
			}
			changed = true
			result[s.SessionID] = s.Current
		default:
			result[s.SessionID] = s.Given
		}
	}

	if changed {
		mark.Versions = versions
		mark.GivenAtMark = givenAtMark
		if err := store.Save(mark); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func rulesCopyStringMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
