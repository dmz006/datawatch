package delivery

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

const rulesSourceType = "rules_version"

var ErrRulesRecordUnclear = errors.New("rules: this session's rules requests cannot be read; nothing is created")

func RulesRequestVersion(r Request) (version string, change int, ok bool) {
	if r.Kind != ReqRules || r.Source.Type != rulesSourceType {
		return "", 0, false
	}
	sep := strings.IndexByte(r.Source.ID, ':')
	if sep < 0 {
		return "", 0, false
	}
	version, changePart := r.Source.ID[:sep], r.Source.ID[sep+1:]
	if strings.IndexByte(version, ':') >= 0 || !versionRe.MatchString(version) {
		return "", 0, false
	}
	change, err := strconv.Atoi(changePart)
	// Itoa round-trip refuses "0", "01", "+1" and every sign, so only a number
	// written the way strconv.Itoa writes it counts as a change.
	if err != nil || change < 1 || strconv.Itoa(change) != changePart {
		return "", 0, false
	}
	return version, change, true
}

func NewestRulesVersion(sessionID string, all []RequestView) (version string, change int, err error) {
	want := Scope{Kind: ScopeSession, ID: sessionID}
	versionOf := map[int]string{}
	for _, v := range all {
		if v.Kind != ReqRules || v.Role != RoleSession || v.Scope != want {
			continue
		}
		vers, change, ok := RulesRequestVersion(v.Request)
		if !ok {
			return "", 0, ErrRulesRecordUnclear
		}
		if other, seen := versionOf[change]; seen && other != vers {
			return "", 0, ErrRulesRecordUnclear
		}
		versionOf[change] = vers
	}
	if len(versionOf) == 0 {
		return "", 0, nil
	}
	highest := 0
	for change := range versionOf {
		if change > highest {
			highest = change
		}
	}
	return versionOf[highest], highest, nil
}

// Several views may hold the same change; the one with the latest Created
// time is the one the session read, so that one wins.
func rulesChangeNewestCreated(sessionID string, highest int, all []RequestView) time.Time {
	want := Scope{Kind: ScopeSession, ID: sessionID}
	latest := time.Time{}
	found := false
	for _, v := range all {
		if v.Kind != ReqRules || v.Role != RoleSession || v.Scope != want {
			continue
		}
		_, change, ok := RulesRequestVersion(v.Request)
		if !ok || change != highest {
			continue
		}
		if !found || v.Created.After(latest) {
			latest, found = v.Created, true
		}
	}
	return latest
}

// A role with no rules still has a version (of nothing), so the version alone
// cannot tell a session that never had rules from one whose rules were removed.
func rulesNothingToTell(text, requested, baseline string) bool {
	return text == "" && requested == "" && baseline == ""
}

func NextRulesRequest(sessionID, baseline string, baselineAt time.Time, current, text string, all []RequestView) (in CreateInput, needed bool, err error) {
	if err := CheckScopeID(sessionID); err != nil {
		return CreateInput{}, false, err
	}
	if !versionRe.MatchString(current) || strings.Contains(current, ":") {
		return CreateInput{}, false, errors.Join(ErrRequestInput, errors.New("a rules version is an identifier without a colon"))
	}
	newestVersion, newestChange, err := NewestRulesVersion(sessionID, all)
	if err != nil {
		return CreateInput{}, false, err
	}
	last := newestVersion
	// baseline is only the comparison when the record says nothing, or when the
	// session got baseline by another route after it last read the newest change.
	if newestChange == 0 || baselineAt.After(rulesChangeNewestCreated(sessionID, newestChange, all)) {
		last = baseline
	}
	if current == last || rulesNothingToTell(text, newestVersion, baseline) {
		return CreateInput{}, false, nil
	}
	change := newestChange + 1
	sourceID := current + ":" + strconv.Itoa(change)
	if err := CheckScopeID(sourceID); err != nil {
		return CreateInput{}, false, err
	}
	key, err := OccurrenceKey("rules", "session@session:"+sessionID, strconv.Itoa(change))
	if err != nil {
		return CreateInput{}, false, err
	}
	return CreateInput{
		Kind:    ReqRules,
		Role:    RoleSession,
		Scope:   Scope{Kind: ScopeSession, ID: sessionID},
		Key:     key,
		Source:  SourceRef{Type: rulesSourceType, ID: sourceID},
		Content: RequestContent{Detail: text},
	}, true, nil
}
