package alerts

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
)

var (
	codeTestHost   = NewCode("test_host_down", "Host %1$s is down", "Down since %2$s", "host", "since")
	codeTestPrompt = NewCode("test_needs_you", "%1$s needs you", "", "who").AsPrompt()
)

func mustPanic(t *testing.T, what string, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s did not panic", what)
		}
	}()
	fn()
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestNewCodeRefusesABadDeclaration(t *testing.T) {
	cases := []struct {
		what        string
		name, title string
		body        string
		args        []string
	}{
		{"duplicate name", "test_host_down", "x", "", nil},
		{"upper case name", "Test_bad", "x", "", nil},
		{"dash in name", "test-bad", "x", "", nil},
		{"name starts with a digit", "1test", "x", "", nil},
		{"name ends in _title", "test_thing_title", "x", "", nil},
		{"name ends in _body", "test_thing_body", "x", "", nil},
		{"empty title", "test_empty_title_x", "", "body", nil},
		{"placeholder for an arg that does not exist", "test_extra_ph", "Hello %1$s", "", nil},
		{"arg never used", "test_unused_arg", "Hello", "", []string{"who"}},
		{"second placeholder missing", "test_gap_ph", "Hello %1$s", "", []string{"a", "b"}},
		{"placeholder past the last arg", "test_past_ph", "Hello %1$s %3$s", "", []string{"a", "b"}},
		{"bare percent sign", "test_percent", "100% sure", "", nil},
		{"unnumbered verb", "test_verb", "Hello %s", "", []string{"a"}},
	}
	for _, c := range cases {
		mustPanic(t, c.what, func() { NewCode(c.name, c.title, c.body, c.args...) })
	}
	for _, name := range []string{"test_gap_ph", "test_past_ph", "test_percent", "test_verb", "test_extra_ph"} {
		if _, _, ok := Render(name, nil); ok {
			t.Errorf("refused code %q was registered", name)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestNewCodeRefusesADollarSWithoutAPercent(t *testing.T) {
	mustPanic(t, "a $s with no % before it", func() { NewCode("test_dollar_s", "cost $s", "") })
	if _, _, ok := Render("test_dollar_s", nil); ok {
		t.Error("refused code test_dollar_s was registered")
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestNewCodeAcceptsPlaceholdersSpreadOverTitleAndBody(t *testing.T) {
	c := NewCode("test_spread_ok", "Title %1$s", "Body %2$s and %1$s again", "a", "b")
	if c.Name() != "test_spread_ok" || c.Title() != "Title %1$s" || c.Body() != "Body %2$s and %1$s again" {
		t.Errorf("accessors = %q %q %q", c.Name(), c.Title(), c.Body())
	}
	if got := c.ArgNames(); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("ArgNames = %v", got)
	}
	if c.IsPrompt() {
		t.Error("a code is not a prompt unless AsPrompt marks it")
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAsPromptMarksTheCodeAndTheNoticeCarriesIt(t *testing.T) {
	if !codeTestPrompt.IsPrompt() {
		t.Error("AsPrompt did not mark the code")
	}
	if codeTestHost.IsPrompt() {
		t.Error("a code declared without AsPrompt is a prompt")
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestNoticeKeepsCodeLevelAndCopiesItsArgs(t *testing.T) {
	args := []string{"web1", "10:00"}
	n := codeTestHost.Notice(LevelWarn, args...)
	args[0] = "changed"
	if n.Code() != "test_host_down" || n.Level() != LevelWarn {
		t.Errorf("notice = %q %q", n.Code(), n.Level())
	}
	if got := n.Args(); !reflect.DeepEqual(got, []string{"web1", "10:00"}) {
		t.Errorf("Args = %v, want the copy made at Notice time", got)
	}
	n.Args()[1] = "tampered"
	if got := n.Args(); got[1] != "10:00" {
		t.Errorf("Args hands out the notice's own slice: %v", got)
	}
	title, body := n.Text()
	if title != "Host web1 is down" || body != "Down since 10:00" {
		t.Errorf("Text = %q, %q", title, body)
	}
	none := NewCode("test_no_args_ok", "Plain", "").Notice(LevelInfo)
	if none.Args() == nil {
		t.Error("a notice with no args holds a nil slice; the wire needs []")
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestNoticeRefusesTheWrongNumberOfArgs(t *testing.T) {
	mustPanic(t, "one arg short", func() { codeTestHost.Notice(LevelInfo, "web1") })
	mustPanic(t, "one arg over", func() { codeTestHost.Notice(LevelInfo, "a", "b", "c") })
	mustPanic(t, "args for a code that takes none", func() { External.Notice(LevelInfo) })
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestRenderFillsPlaceholdersInOnePass(t *testing.T) {
	title, body, ok := Render("test_host_down", []string{"%2$s", "x"})
	if !ok || title != "Host %2$s is down" || body != "Down since x" {
		t.Errorf("Render = %q, %q, %v: an arg that holds a placeholder was expanded again", title, body, ok)
	}
	if title, body, ok := Render("test_needs_you", []string{"Ann"}); !ok || title != "Ann needs you" || body != "" {
		t.Errorf("Render of an empty body = %q, %q, %v", title, body, ok)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestRenderRefusesAnUnknownCodeAndAWrongArgCount(t *testing.T) {
	if _, _, ok := Render("no_such_code", nil); ok {
		t.Error("an unknown code rendered")
	}
	if _, _, ok := Render("test_host_down", []string{"only one"}); ok {
		t.Error("a short arg list rendered")
	}
	if _, _, ok := Render("test_host_down", []string{"a", "b", "c"}); ok {
		t.Error("a long arg list rendered")
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestExternalCodeCarriesACallersTitleAndBody(t *testing.T) {
	n := ExternalNotice(LevelError, "Disk full", "on /data")
	if n.Code() != "external" || !reflect.DeepEqual(n.Args(), []string{"Disk full", "on /data"}) || n.Level() != LevelError {
		t.Errorf("notice = %q %v %q", n.Code(), n.Args(), n.Level())
	}
	if title, body := n.Text(); title != "Disk full" || body != "on /data" {
		t.Errorf("Text = %q, %q", title, body)
	}
	if External.Title() != "%1$s" || External.Body() != "%2$s" {
		t.Errorf("external catalog = %q, %q", External.Title(), External.Body())
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestRegisteredIsSortedByNameAndHoldsExternal(t *testing.T) {
	list := Registered()
	names := make([]string, len(list))
	for i, c := range list {
		names[i] = c.Name()
	}
	if !sort.StringsAreSorted(names) {
		t.Errorf("Registered is not sorted: %v", names)
	}
	if !strings.Contains(","+strings.Join(names, ",")+",", ",external,") {
		t.Errorf("Registered lacks external: %v", names)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestParseLevelMapsTheThreeWordsAndDefaultsToInfo(t *testing.T) {
	for word, want := range map[string]Level{"info": LevelInfo, "warn": LevelWarn, "error": LevelError, "": LevelInfo, "fatal": LevelInfo, "WARN": LevelInfo} {
		if got := ParseLevel(word); got != want {
			t.Errorf("ParseLevel(%q) = %q, want %q", word, got, want)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestNoticeHasNoExportedField(t *testing.T) {
	typ := reflect.TypeOf(Notice{})
	for i := 0; i < typ.NumField(); i++ {
		if typ.Field(i).IsExported() {
			t.Errorf("Notice has the exported field %s: text must come through the catalog", typ.Field(i).Name)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertWireTypeHasNoTextField(t *testing.T) {
	var keys []string
	typ := reflect.TypeOf(Alert{})
	for i := 0; i < typ.NumField(); i++ {
		tag := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		if tag != "" && tag != "-" {
			keys = append(keys, tag)
		}
	}
	sort.Strings(keys)
	want := []string{"args", "code", "created_at", "id", "level", "prompt", "read", "session_id", "source"}
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("Alert JSON fields = %v, want %v", keys, want)
	}
	b, _ := json.Marshal(Alert{})
	if strings.Contains(string(b), `"title"`) || strings.Contains(string(b), `"body"`) {
		t.Errorf("an alert marshals a sentence: %s", b)
	}
}
