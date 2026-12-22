package server

import (
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
)

var localePlaceholderRe = regexp.MustCompile(`%\d+\$[ds]`)

func planningRoutingKeys(t *testing.T, en map[string]string) []string {
	t.Helper()
	var keys []string
	for k := range en {
		if strings.HasPrefix(k, "planning_routing_") {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		t.Fatal("en.json has no planning_routing_ keys")
	}
	slices.Sort(keys)
	return keys
}

// Source: AGENT.md, "Localization Rule": Add the same key to de.json, es.json, fr.json, ja.json; operator 2026-12-16: the agent has always done it.
func TestLocalesPlanningRoutingValuesAreTranslated(t *testing.T) {
	sameWordAllowed := map[string]map[string]string{
		"de": {"planning_routing_result_fallback": "German uses the loan word Fallback"},
		"es": {"planning_routing_no": "the Spanish word for no is no"},
	}
	en := loadLocaleBundle(t, "en")
	for _, lang := range []string{"de", "es", "fr", "ja"} {
		bundle := loadLocaleBundle(t, lang)
		for _, k := range planningRoutingKeys(t, en) {
			v, ok := bundle[k]
			switch {
			case !ok:
				t.Errorf("locale %s is missing %s", lang, k)
			case strings.TrimSpace(v) == "":
				t.Errorf("locale %s has an empty value for %s", lang, k)
			case v == en[k] && strings.IndexFunc(en[k], unicode.IsLetter) >= 0 && sameWordAllowed[lang][k] == "":
				t.Errorf("locale %s still has the English value for %s: %q", lang, k, v)
			}
		}
	}
}

// Source: AGENT.md, "Localization Rule": Add the same key to de.json, es.json, fr.json, ja.json (a translation keeps what the English string shows).
func TestLocalesPlanningRoutingPlaceholdersMatchEnglish(t *testing.T) {
	placeholders := func(s string) []string {
		p := localePlaceholderRe.FindAllString(s, -1)
		slices.Sort(p)
		return p
	}
	en := loadLocaleBundle(t, "en")
	for _, lang := range []string{"de", "es", "fr", "ja"} {
		bundle := loadLocaleBundle(t, lang)
		for _, k := range planningRoutingKeys(t, en) {
			if got, want := placeholders(bundle[k]), placeholders(en[k]); !reflect.DeepEqual(got, want) {
				t.Errorf("locale %s key %s has placeholders %v, English has %v", lang, k, got, want)
			}
		}
	}
}

func checksConfigViewerKeys(t *testing.T, en map[string]string) []string {
	t.Helper()
	var keys []string
	for k := range en {
		if strings.HasPrefix(k, "checks_") || strings.HasPrefix(k, "config_viewer_") {
			keys = append(keys, k)
		}
	}
	if len(keys) < 26 {
		t.Fatalf("en.json has %d checks_/config_viewer_ keys, want at least 26", len(keys))
	}
	slices.Sort(keys)
	return keys
}

// Source: AGENT.md, "Localization Rule": Add the same key to de.json, es.json, fr.json, ja.json.
func TestLocalesChecksAndConfigViewerValuesAreTranslated(t *testing.T) {
	sameWordAllowed := map[string]map[string]string{
		"es": {"checks_ship_no": "the Spanish word for no is no"},
	}
	en := loadLocaleBundle(t, "en")
	for _, lang := range []string{"de", "es", "fr", "ja"} {
		bundle := loadLocaleBundle(t, lang)
		for _, k := range checksConfigViewerKeys(t, en) {
			v, ok := bundle[k]
			switch {
			case !ok:
				t.Errorf("locale %s is missing %s", lang, k)
			case strings.TrimSpace(v) == "":
				t.Errorf("locale %s has an empty value for %s", lang, k)
			case v == en[k] && strings.IndexFunc(en[k], unicode.IsLetter) >= 0 && sameWordAllowed[lang][k] == "":
				t.Errorf("locale %s still has the English value for %s: %q", lang, k, v)
			}
		}
	}
}

// Source: AGENT.md, "Localization Rule": a translation keeps what the English string shows.
func TestLocalesChecksAndConfigViewerPlaceholdersMatchEnglish(t *testing.T) {
	placeholders := func(s string) []string {
		p := localePlaceholderRe.FindAllString(s, -1)
		slices.Sort(p)
		return p
	}
	en := loadLocaleBundle(t, "en")
	for _, lang := range []string{"de", "es", "fr", "ja"} {
		bundle := loadLocaleBundle(t, lang)
		for _, k := range checksConfigViewerKeys(t, en) {
			if got, want := placeholders(bundle[k]), placeholders(en[k]); !reflect.DeepEqual(got, want) {
				t.Errorf("locale %s key %s has placeholders %v, English has %v", lang, k, got, want)
			}
		}
	}
}
