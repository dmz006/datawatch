package server

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyArchitectureTableListsEveryCode(t *testing.T) {
	raw, err := os.ReadFile("../../docs/architecture.md")
	if err != nil {
		t.Fatal(err)
	}
	_, table, ok := strings.Cut(string(raw), "| code | args in order | English sentence |\n|---|---|---|\n")
	if !ok {
		t.Fatal("docs/architecture.md has no daemon reply code table")
	}
	table, _, _ = strings.Cut(table, "\n\n")
	row := regexp.MustCompile("^\\| `([a-z0-9_]+)` \\| ([a-z, ]+) \\| `(.*)` \\|$")
	var got []string
	for _, line := range strings.Split(strings.TrimRight(table, "\n"), "\n") {
		m := row.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("table row %q is not code, args, sentence", line)
		}
		got = append(got, m[1]+" | "+m[2]+" | "+m[3])
	}
	var want []string
	for _, c := range registeredReplyCodes() {
		args := strings.Join(c.argNames, ", ")
		if args == "" {
			args = "none"
		}
		want = append(want, c.name+" | "+args+" | "+strings.ReplaceAll(c.english, "\n", `\n`))
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("docs/architecture.md table differs from the registry\ngot:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
