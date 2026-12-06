package delivery

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

var ErrRuleItem = errors.New("rules: a rule or who it is for cannot be told; no version is made")

type RuleItem struct {
	ID       string
	Project  string
	AllRoles bool
	Roles    []string
	Text     string
}

type RuleInput struct {
	ID   string
	Read func(ctx context.Context) ([]RuleItem, error)
}

type RulesBundle struct {
	Version   string
	Text      string
	ItemIDs   []string
	Uncovered []string
	// Measured so a size per role can be chosen from real figures; runes, not bytes.
	Chars         int
	CharsBySource map[string]int
}

type rulesBundlePair struct {
	id     string
	text   string
	source string
}

func BuildRulesBundle(ctx context.Context, inputs []RuleInput, uncovered []string, role, project string) (RulesBundle, error) {
	if role == "" {
		return RulesBundle{}, fmt.Errorf("rules: no role: %w", ErrRuleItem)
	}

	var applying []rulesBundlePair
	seen := map[string]bool{}

	for n, in := range inputs {
		// A rejected ID may be free rule text, so errors give its position instead of the value.
		if err := CheckScopeID(in.ID); err != nil {
			return RulesBundle{}, fmt.Errorf("rules: input %d: id rejected: %w", n, ErrRuleItem)
		}
		if in.Read == nil {
			return RulesBundle{}, fmt.Errorf("rules: input %s: no reader: %w", in.ID, ErrRuleItem)
		}
		items, err := in.Read(ctx)
		if err != nil {
			// A read error may quote rule words, which errors must not hold.
			return RulesBundle{}, fmt.Errorf("rules: input %s: read failed: %w", in.ID, ErrRuleItem)
		}
		for k, it := range items {
			if err := CheckScopeID(it.ID); err != nil {
				return RulesBundle{}, fmt.Errorf("rules: input %s: item %d: id rejected: %w", in.ID, k, ErrRuleItem)
			}
			if !it.AllRoles && len(it.Roles) == 0 {
				return RulesBundle{}, fmt.Errorf("rules: item %s: no audience: %w", it.ID, ErrRuleItem)
			}
			for _, r := range it.Roles {
				if r == "" {
					return RulesBundle{}, fmt.Errorf("rules: item %s: empty role: %w", it.ID, ErrRuleItem)
				}
			}
			if it.Project != "" && it.Project != project {
				continue
			}
			matches := it.AllRoles
			if !matches {
				for _, r := range it.Roles {
					if r == role {
						matches = true
						break
					}
				}
			}
			if !matches {
				continue
			}
			if seen[it.ID] {
				return RulesBundle{}, fmt.Errorf("rules: item %s: duplicate: %w", it.ID, ErrRuleItem)
			}
			seen[it.ID] = true
			applying = append(applying, rulesBundlePair{id: it.ID, text: it.Text, source: in.ID})
		}
	}

	sort.Slice(applying, func(i, j int) bool { return applying[i].id < applying[j].id })

	unique := map[string]bool{}
	uniq := make([]string, 0, len(uncovered))
	for n, u := range uncovered {
		if err := CheckScopeID(u); err != nil {
			return RulesBundle{}, fmt.Errorf("rules: uncovered %d: id rejected: %w", n, ErrRuleItem)
		}
		if !unique[u] {
			unique[u] = true
			uniq = append(uniq, u)
		}
	}
	sort.Strings(uniq)

	h := sha256.New()
	var length [8]byte
	var text strings.Builder
	ids := make([]string, 0, len(applying))
	bySource := map[string]int{}
	chars := 0
	for _, p := range applying {
		piece := "[" + p.id + "]\n" + p.text + "\n"
		text.WriteString(piece)
		n := utf8.RuneCountInString(piece)
		bySource[p.source] += n
		chars += n
		binary.BigEndian.PutUint64(length[:], uint64(len(p.id)))
		h.Write(length[:])
		h.Write([]byte(p.id))
		binary.BigEndian.PutUint64(length[:], uint64(len(p.text)))
		h.Write(length[:])
		h.Write([]byte(p.text))
		ids = append(ids, p.id)
	}

	return RulesBundle{
		Version:       "rv1." + hex.EncodeToString(h.Sum(nil)),
		Text:          text.String(),
		ItemIDs:       ids,
		Uncovered:     uniq,
		Chars:         chars,
		CharsBySource: bySource,
	}, nil
}
