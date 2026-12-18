package server

import (
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/alerts"
)

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertEnglishBundleEqualsCatalog(t *testing.T) {
	en := loadLocaleBundle(t, "en")
	for _, c := range alerts.Registered() {
		for suffix, want := range map[string]string{"_title": c.Title(), "_body": c.Body()} {
			key := "daemon_alert_" + c.Name() + suffix
			if got, ok := en[key]; !ok || got != want {
				t.Errorf("en.json %s = %q (present %v), the catalog says %q", key, got, ok, want)
			}
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertCodesHaveLocaleKeys(t *testing.T) {
	bundles := map[string]map[string]string{}
	for _, lang := range requiredLocales {
		bundles[lang] = loadLocaleBundle(t, lang)
	}
	for _, c := range alerts.Registered() {
		for suffix, english := range map[string]string{"_title": c.Title(), "_body": c.Body()} {
			key := "daemon_alert_" + c.Name() + suffix
			enSet := placeholderSet(english)
			for _, lang := range requiredLocales {
				v, ok := bundles[lang][key]
				if !ok {
					t.Errorf("%s.json: key %s is missing", lang, key)
					continue
				}
				if english != "" && strings.TrimSpace(v) == "" {
					t.Errorf("%s.json: key %s must have a value", lang, key)
				}
				if english == "" && v != "" {
					t.Errorf("%s.json: key %s must be empty, the catalog has no text", lang, key)
				}
				got := placeholderSet(v)
				for p := range enSet {
					if !got[p] {
						t.Errorf("%s.json %s lacks placeholder %s", lang, key, p)
					}
				}
				for p := range got {
					if !enSet[p] {
						t.Errorf("%s.json %s has placeholder %s that en lacks", lang, key, p)
					}
				}
			}
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertLocaleKeysAreRegistered(t *testing.T) {
	registered := map[string]bool{}
	for _, c := range alerts.Registered() {
		registered["daemon_alert_"+c.Name()+"_title"] = true
		registered["daemon_alert_"+c.Name()+"_body"] = true
	}
	for _, lang := range requiredLocales {
		for k := range loadLocaleBundle(t, lang) {
			if strings.HasPrefix(k, "daemon_alert_") && !registered[k] {
				t.Errorf("%s.json key %s belongs to no registered alert code", lang, k)
			}
		}
	}
}
