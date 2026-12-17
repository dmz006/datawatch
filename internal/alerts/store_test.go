package alerts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func wireKeys(t *testing.T, a *Alert) []string {
	t.Helper()
	b, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAddNoticeStoresCodeArgsPromptLevelAndSession(t *testing.T) {
	s := tempStore(t)
	a := s.AddNotice(codeTestPrompt.Notice(LevelWarn, "Ann"), "sess-9")
	if a.Code != "test_needs_you" || !reflect.DeepEqual(a.Args, []string{"Ann"}) || !a.Prompt || a.Level != LevelWarn || a.SessionID != "sess-9" || a.Source != "" {
		t.Errorf("alert = %+v", a)
	}
	b := s.AddNotice(codeTestHost.Notice(LevelInfo, "web1", "10:00"), "")
	if b.Prompt {
		t.Error("a code that is not a prompt stored prompt=true")
	}
	if title, body := b.Text(); title != "Host web1 is down" || body != "Down since 10:00" {
		t.Errorf("Text = %q, %q", title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAddSystemNoticeAndSkipCommFanoutNoticeSetTheirFlags(t *testing.T) {
	s := tempStore(t)
	sys := s.AddSystemNotice(codeTestHost.Notice(LevelError, "a", "b"))
	if sys.Source != "system" || sys.SessionID != "" || sys.SkipCommFanout {
		t.Errorf("system alert = %+v", sys)
	}
	skip := s.AddSkipCommFanoutNotice(codeTestHost.Notice(LevelInfo, "a", "b"))
	if !skip.SkipCommFanout || skip.SessionID != "" || skip.Source != "" {
		t.Errorf("skip alert = %+v", skip)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestEmitNoticeGoesToTheGlobalStoreAndIsSilentWithoutOne(t *testing.T) {
	SetGlobal(nil)
	EmitNotice(codeTestHost.Notice(LevelInfo, "a", "b"))
	s := tempStore(t)
	SetGlobal(s)
	defer SetGlobal(nil)
	EmitNotice(codeTestHost.Notice(LevelWarn, "web2", "now"))
	list := s.List()
	if len(list) != 1 || list[0].Code != "test_host_down" || list[0].Source != "system" || list[0].Level != LevelWarn {
		t.Errorf("global emit stored %+v", list)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestStoredAlertJSONHasExactlyTheWireKeys(t *testing.T) {
	s := tempStore(t)
	a := s.AddNotice(External.Notice(LevelInfo, "t", ""), "")
	want := []string{"args", "code", "created_at", "id", "level", "prompt", "read"}
	if got := wireKeys(t, a); !reflect.DeepEqual(got, want) {
		t.Errorf("keys = %v, want %v", got, want)
	}
	b, _ := json.Marshal(s.AddNotice(codeTestHost.Notice(LevelInfo, "a", "b"), "sess"))
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m["session_id"] != "sess" {
		t.Errorf("session_id missing from %s", b)
	}
	none, _ := json.Marshal(s.AddNotice(NewCode("test_no_args_wire", "Plain", "").Notice(LevelInfo), ""))
	_ = json.Unmarshal(none, &m)
	if args, ok := m["args"].([]any); !ok || len(args) != 0 {
		t.Errorf("args = %v in %s, want an empty array", m["args"], none)
	}
	if p, ok := m["prompt"].(bool); !ok || p {
		t.Errorf("prompt = %v in %s, want false present", m["prompt"], none)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestBuildStepWrappersStoreTheExternalCode(t *testing.T) {
	s := tempStore(t)
	for name, a := range map[string]*Alert{
		"Add":               s.Add(LevelWarn, "T1", "B1", "sess"),
		"AddSystem":         s.AddSystem(LevelWarn, "T1", "B1"),
		"AddSkipCommFanout": s.AddSkipCommFanout(LevelWarn, "T1", "B1"),
		"AddExternal":       s.AddExternal(LevelWarn, "T1", "B1"),
	} {
		if a.Code != "external" || !reflect.DeepEqual(a.Args, []string{"T1", "B1"}) || a.Prompt {
			t.Errorf("%s stored %+v", name, a)
		}
	}
	if got := s.AddExternal(LevelInfo, "x", "y"); got.Source != "system" {
		t.Errorf("AddExternal source = %q", got.Source)
	}
	SetGlobal(s)
	defer SetGlobal(nil)
	EmitSystem(LevelError, "T2", "B2")
	if first := s.List()[0]; first.Code != "external" || first.Args[0] != "T2" || first.Source != "system" {
		t.Errorf("EmitSystem stored %+v", first)
	}
}

func writeStoreFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "alerts.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAFileInTheOldFormatLoadsNoAlertsAndIsRewrittenClean(t *testing.T) {
	old := `[{"id":"a1","level":"info","title":"Old","body":"text","read":false,"created_at":"2026-01-01T00:00:00Z"}]`
	path := writeStoreFile(t, old)
	s, err := NewStore(path)
	if err != nil {
		t.Fatalf("old file refused: %v", err)
	}
	if s.Count() != 0 || s.UnreadCount() != 0 {
		t.Errorf("old records loaded: %d", s.Count())
	}
	s.AddNotice(codeTestHost.Notice(LevelInfo, "a", "b"), "")
	raw, _ := os.ReadFile(path)
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 1 {
		t.Fatalf("file after save = %s (%v)", raw, err)
	}
	if _, has := rows[0]["title"]; has {
		t.Errorf("the rewritten file still holds an old record: %s", raw)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAFileWithCodedAndOldRecordsKeepsOnlyTheCodedOnes(t *testing.T) {
	mixed := `[
 {"id":"old1","level":"info","title":"Old","body":"x","read":false,"created_at":"2026-01-01T00:00:00Z"},
 {"id":"new1","level":"warn","code":"test_host_down","args":["w","t"],"prompt":false,"read":false,"created_at":"2026-01-02T00:00:00Z"},
 {"id":"gone1","level":"warn","code":"no_such_code","args":[],"prompt":false,"read":false,"created_at":"2026-01-03T00:00:00Z"},
 {"id":"prompt1","level":"info","code":"test_needs_you","args":["Bob"],"prompt":true,"read":false,"created_at":"2026-01-04T00:00:00Z"}
]`
	s, err := NewStore(writeStoreFile(t, mixed))
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, a := range s.List() {
		ids = append(ids, a.ID)
	}
	if !reflect.DeepEqual(ids, []string{"prompt1", "new1"}) {
		t.Errorf("loaded ids = %v, want the coded ones only", ids)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAWrongArgCountInAStoredRecordIsNotLoaded(t *testing.T) {
	bad := `[{"id":"short","level":"info","code":"test_host_down","args":["only one"],"prompt":false,"read":false,"created_at":"2026-01-02T00:00:00Z"}]`
	s, err := NewStore(writeStoreFile(t, bad))
	if err != nil || s.Count() != 0 {
		t.Errorf("a record with the wrong arg count loaded: count %d err %v", s.Count(), err)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestANullEntryInAStoredFileIsSkippedAndTheRestLoad(t *testing.T) {
	withNull := `[null,
 {"id":"gone2","level":"info","code":"no_such_code","args":[],"prompt":false,"read":false,"created_at":"2026-01-03T00:00:00Z"},
 {"id":"ok1","level":"warn","code":"test_host_down","args":["w","t"],"prompt":false,"read":false,"created_at":"2026-01-02T00:00:00Z"}
]`
	s, err := NewStore(writeStoreFile(t, withNull))
	if err != nil {
		t.Fatal(err)
	}
	if s.Count() != 1 || s.List()[0].ID != "ok1" {
		t.Errorf("loaded %d alerts, want only ok1", s.Count())
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestCodedAlertsReloadFromDiskWithTheirFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alerts.json")
	s, _ := NewStore(path)
	a := s.AddNotice(codeTestPrompt.Notice(LevelWarn, "Ann"), "sess-1")
	again, err := NewStore(path)
	if err != nil || again.Count() != 1 {
		t.Fatalf("reload: count %d err %v", again.Count(), err)
	}
	got := again.List()[0]
	if got.ID != a.ID || got.Code != a.Code || !reflect.DeepEqual(got.Args, a.Args) || !got.Prompt || got.SessionID != "sess-1" {
		t.Errorf("reloaded %+v, want %+v", got, a)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestCodedAlertsKeepPagingReadStateCapAndListeners(t *testing.T) {
	s := tempStore(t)
	var heard []string
	s.AddListener(func(a *Alert) { heard = append(heard, a.Code) })
	for i := 0; i < 505; i++ {
		s.AddSystemNotice(codeTestHost.Notice(LevelInfo, "h", "t"))
	}
	if s.Count() != 500 || len(heard) != 505 || heard[0] != "test_host_down" {
		t.Errorf("count %d, listener calls %d", s.Count(), len(heard))
	}
	first := s.List()[0]
	if err := s.MarkRead(first.ID); err != nil || s.UnreadCount() != 499 {
		t.Errorf("MarkRead: %v, unread %d", err, s.UnreadCount())
	}
	page, more, err := s.Page(PageOptions{Limit: 3, UnreadOnly: true})
	if err != nil || len(page) != 3 || !more || page[0].Read {
		t.Errorf("page = %d more %v err %v", len(page), more, err)
	}
	if page[0].Code != "test_host_down" || len(page[0].Args) != 2 {
		t.Errorf("page item lost its fields: %+v", page[0])
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestPromptOfAStoredAlertComesFromTheCatalogNotTheFile(t *testing.T) {
	stale := `[{"id":"p1","level":"info","code":"test_needs_you","args":["Bob"],"prompt":false,"read":false,"created_at":"2026-01-04T00:00:00Z"},
 {"id":"p2","level":"info","code":"test_host_down","args":["w","t"],"prompt":true,"read":false,"created_at":"2026-01-05T00:00:00Z"}]`
	s, err := NewStore(writeStoreFile(t, stale))
	if err != nil {
		t.Fatal(err)
	}
	prompts := map[string]bool{}
	for _, a := range s.List() {
		prompts[a.ID] = a.Prompt
	}
	if !prompts["p1"] || prompts["p2"] {
		t.Errorf("prompt flags = %v, want p1 true and p2 false from the catalog", prompts)
	}
}
