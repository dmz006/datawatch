package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var replyTranslatedLocales = []string{"de", "es", "fr", "ja"}

type replySameAsEnglish struct {
	lang, code, why string
}

var replyMayEqualEnglish = []replySameAsEnglish{
	{"de", "command_output", "only the placeholder"},
	{"es", "command_output", "only the placeholder"},
	{"fr", "command_output", "only the placeholder"},
	{"ja", "command_output", "only the placeholder"},
	{"es", "command_error", "Error is the Spanish word"},
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyTranslationsAreTranslated(t *testing.T) {
	en := loadLocaleBundle(t, "en")
	allowed := map[string]bool{}
	for _, a := range replyMayEqualEnglish {
		allowed[a.lang+"/"+a.code] = true
	}
	for _, lang := range replyTranslatedLocales {
		bundle := loadLocaleBundle(t, lang)
		for _, c := range registeredReplyCodes() {
			switch v := bundle[c.key()]; {
			case v == "":
				t.Errorf("%s.json has no value for %s", lang, c.key())
			case v == en[c.key()] && !allowed[lang+"/"+c.name]:
				t.Errorf("%s.json %s is still the English sentence %q", lang, c.key(), v)
			}
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyPlaceholdersKeepOrder(t *testing.T) {
	for _, lang := range append([]string{"en"}, replyTranslatedLocales...) {
		bundle := loadLocaleBundle(t, lang)
		for _, c := range registeredReplyCodes() {
			v := bundle[c.key()]
			found := replyPlaceholderRe.FindAllStringSubmatch(v, -1)
			seen := map[int]bool{}
			for _, m := range found {
				n, _ := strconv.Atoi(m[1])
				seen[n] = true
			}
			ok := len(seen) == len(c.argNames) && strings.Count(v, "%") == len(found)
			for i := 1; i <= len(c.argNames); i++ {
				ok = ok && seen[i]
			}
			if !ok {
				t.Errorf("%s.json %s = %q, want exactly the placeholders 1 to %d", lang, c.key(), v, len(c.argNames))
			}
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyJapaneseAndGermanHaveNoEnglishSentence(t *testing.T) {
	words := regexp.MustCompile(`[A-Za-z]+(?: [A-Za-z]+){2,}`)
	strip := strings.NewReplacer("datawatch setup ebpf", "|")
	plain := func(s string) string { return replyPlaceholderRe.ReplaceAllString(strip.Replace(s), "|") }
	en := loadLocaleBundle(t, "en")
	ja := loadLocaleBundle(t, "ja")
	de := loadLocaleBundle(t, "de")
	for _, c := range registeredReplyCodes() {
		if run := words.FindString(plain(ja[c.key()])); run != "" {
			t.Errorf("ja.json %s holds the English words %q", c.key(), run)
		}
		for _, run := range words.FindAllString(plain(en[c.key()]), -1) {
			w := strings.Fields(run)
			for i := 0; i+3 <= len(w); i++ {
				if three := strings.Join(w[i:i+3], " "); strings.Contains(de[c.key()], three) {
					t.Errorf("de.json %s holds the English words %q", c.key(), three)
				}
			}
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyKeysSitInEveryBundleOnce(t *testing.T) {
	for _, lang := range append([]string{"en"}, replyTranslatedLocales...) {
		raw, err := fs.ReadFile(webFS, localePathPrefix+lang+".json")
		if err != nil {
			t.Fatal(err)
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		if _, err := dec.Token(); err != nil {
			t.Fatal(err)
		}
		count := map[string]int{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				t.Fatal(err)
			}
			var v json.RawMessage
			if err := dec.Decode(&v); err != nil {
				t.Fatal(err)
			}
			if k := fmt.Sprint(key); strings.HasPrefix(k, "daemon_reply_") {
				count[k]++
			}
		}
		if len(count) != len(registeredReplyCodes()) {
			t.Errorf("%s.json has %d daemon_reply keys, %d codes are registered", lang, len(count), len(registeredReplyCodes()))
		}
		for k, n := range count {
			if n != 1 {
				t.Errorf("%s.json has %s %d times", lang, k, n)
			}
		}
	}
}
