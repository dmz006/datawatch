package headless

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

const sid = "3b2f1c9e-1111-4222-8333-444455556666"

const (
	lineInit        = `{"type":"system","subtype":"init","session_id":"` + sid + `","cwd":"/work","model":"claude-sonnet-5-5","permissionMode":"default","tools":["Bash","Read"]}`
	lineText        = `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Done."}]},"session_id":"` + sid + `"}`
	lineTwoBlocks   = `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Running."},{"type":"tool_use","id":"toolu_01","name":"Bash","input":{"command":"ls"}}]},"session_id":"` + sid + `"}`
	lineToolResult  = `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_01","content":"a\nb","is_error":false}]},"session_id":"` + sid + `"}`
	lineToolErr     = `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_02","content":[{"type":"text","text":"denied"}],"is_error":true}]},"session_id":"` + sid + `"}`
	lineRetry       = `{"type":"system","subtype":"api_retry","attempt":1,"error_status":429,"usage_limit":{"resets_at":"2026-12-22T21:00:00Z"},"session_id":"` + sid + `"}`
	lineRetryNoTime = `{"type":"system","subtype":"api_retry","attempt":2,"error_status":529,"session_id":"` + sid + `"}`
	lineDenied      = `{"type":"system","subtype":"permission_denied","tool_name":"Bash","session_id":"` + sid + `"}`
	linePartial     = `{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Do"}},"session_id":"` + sid + `"}`
	lineResultOK    = `{"type":"result","subtype":"success","is_error":false,"duration_ms":1234,"num_turns":2,"result":"Done.","session_id":"` + sid + `","total_cost_usd":0.0123}`
	lineResultErr   = `{"type":"result","subtype":"error_max_turns","is_error":true,"session_id":"` + sid + `","total_cost_usd":0.5}`
	lineUnknown     = `{"type":"rate_limit_event","info":{"x":1}}`
)

// Source: docs/datawatch-definitions.md, "### Headless event": the session id of a headless run is kept on every event it sends.
func TestParseClaudeInitCarriesTheSessionID(t *testing.T) {
	evs, err := ParseClaudeLine([]byte(lineInit))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Kind != KindInit || evs[0].SessionID != sid {
		t.Fatalf("init = %+v, want one init event with the session id", evs)
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": one line of the run gives one event for each block of its message.
func TestParseClaudeAssistantGivesOneEventPerBlock(t *testing.T) {
	evs, err := ParseClaudeLine([]byte(lineTwoBlocks))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].Kind != KindText || evs[0].Text != "Running." || evs[1].Kind != KindToolUse {
		t.Fatalf("two blocks = %+v, want a text event then a tool call", evs)
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": a tool call keeps its id, its tool name and its input unchanged.
func TestParseClaudeToolUseKeepsIDNameAndInput(t *testing.T) {
	evs, err := ParseClaudeLine([]byte(lineTwoBlocks))
	if err != nil {
		t.Fatal(err)
	}
	tu := evs[1]
	if tu.ToolID != "toolu_01" || tu.ToolName != "Bash" {
		t.Fatalf("tool call id/name = %q/%q", tu.ToolID, tu.ToolName)
	}
	var in map[string]string
	if err := json.Unmarshal(tu.ToolInput, &in); err != nil || in["command"] != "ls" {
		t.Fatalf("tool input = %s, want {\"command\":\"ls\"}", tu.ToolInput)
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": a tool result says whether it is an error and carries its text.
func TestParseClaudeToolResultMarksAnError(t *testing.T) {
	ok, err := ParseClaudeLine([]byte(lineToolResult))
	if err != nil {
		t.Fatal(err)
	}
	if len(ok) != 1 || ok[0].Kind != KindToolResult || ok[0].ToolID != "toolu_01" || ok[0].IsError || ok[0].Text != "a\nb" {
		t.Fatalf("tool result = %+v", ok)
	}
	bad, err := ParseClaudeLine([]byte(lineToolErr))
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) != 1 || !bad[0].IsError || bad[0].Text != "denied" {
		t.Fatalf("tool error result = %+v, want is_error with the block text", bad)
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": a retry carries the time the usage limit resets, and no time when the line has none.
func TestParseClaudeRetryCarriesTheResetTime(t *testing.T) {
	want := time.Date(2026, 12, 22, 21, 0, 0, 0, time.UTC)
	evs, err := ParseClaudeLine([]byte(lineRetry))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Kind != KindRetry || !evs[0].ResetsAt.Equal(want) {
		t.Fatalf("retry (RFC 3339) = %+v, want reset at %v", evs, want)
	}
	unix := `{"type":"system","subtype":"api_retry","usage_limit":{"resets_at":` + "1797973200" + `},"session_id":"` + sid + `"}`
	evs, err = ParseClaudeLine([]byte(unix))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || !evs[0].ResetsAt.Equal(time.Unix(1797973200, 0)) {
		t.Fatalf("retry (Unix seconds) = %+v", evs)
	}
	evs, err = ParseClaudeLine([]byte(lineRetryNoTime))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Kind != KindRetry || !evs[0].ResetsAt.IsZero() {
		t.Fatalf("retry without a reset time = %+v, want a zero time", evs)
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": a denied permission names the tool that was denied.
func TestParseClaudePermissionDeniedNamesTheTool(t *testing.T) {
	evs, err := ParseClaudeLine([]byte(lineDenied))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Kind != KindPermissionDenied || evs[0].ToolName != "Bash" {
		t.Fatalf("permission denied = %+v", evs)
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": a partial stream event carries the text it adds.
func TestParseClaudeStreamEventIsAPartialWithItsText(t *testing.T) {
	evs, err := ParseClaudeLine([]byte(linePartial))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Kind != KindPartial || evs[0].Text != "Do" {
		t.Fatalf("partial = %+v", evs)
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": the result line carries the cost, and any outcome other than success is an error.
func TestParseClaudeResultCarriesCostAndOutcome(t *testing.T) {
	ok, err := ParseClaudeLine([]byte(lineResultOK))
	if err != nil {
		t.Fatal(err)
	}
	if len(ok) != 1 || ok[0].Kind != KindResult || ok[0].IsError || ok[0].CostUSD != 0.0123 || ok[0].Text != "Done." {
		t.Fatalf("result ok = %+v", ok)
	}
	bad, err := ParseClaudeLine([]byte(lineResultErr))
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) != 1 || !bad[0].IsError || bad[0].CostUSD != 0.5 || bad[0].Subtype != "error_max_turns" {
		t.Fatalf("result error = %+v", bad)
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": a line of a kind the reader does not know is kept as an other event, never an error.
func TestParseClaudeUnknownTypeIsKeptRawNotAnError(t *testing.T) {
	evs, err := ParseClaudeLine([]byte(lineUnknown))
	if err != nil {
		t.Fatalf("unknown type returned error %v", err)
	}
	if len(evs) != 1 || evs[0].Kind != KindOther || string(evs[0].Raw) != lineUnknown {
		t.Fatalf("unknown = %+v, want one other event with the raw line", evs)
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": a blank line is nothing, and a line that is not a JSON object is an error that does not repeat its text, bare null included.
func TestParseClaudeBlankIsNothingAndGarbageIsNotJSON(t *testing.T) {
	evs, err := ParseClaudeLine([]byte("   "))
	if err != nil || evs != nil {
		t.Fatalf("blank = %+v, %v", evs, err)
	}
	_, err = ParseClaudeLine([]byte("not json SECRET-TEXT"))
	if !errors.Is(err, ErrNotJSON) {
		t.Fatalf("garbage error = %v, want ErrNotJSON", err)
	}
	if strings.Contains(err.Error(), "SECRET-TEXT") {
		t.Fatalf("error repeats the line: %v", err)
	}
	_, err = ParseClaudeLine([]byte("null"))
	if !errors.Is(err, ErrNotJSON) {
		t.Fatalf("null error = %v, want ErrNotJSON", err)
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": the raw line is a copy, so a later change to the caller's bytes does not change the event.
func TestParseClaudeRawIsACopy(t *testing.T) {
	b := []byte(lineUnknown)
	evs, err := ParseClaudeLine(b)
	if err != nil || len(evs) != 1 {
		t.Fatalf("parse = %+v, %v", evs, err)
	}
	b[0] = 'X'
	if string(evs[0].Raw) != lineUnknown {
		t.Fatalf("raw changed with the caller's slice: %s", evs[0].Raw)
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": a line of a kind not listed is kept as an other event that names its subtype.
func TestParseClaudeOtherKindsKeepTheirSubtype(t *testing.T) {
	cases := []struct {
		name, line, subtype string
	}{
		{"other block", `{"type":"assistant","message":{"content":[{"type":"thinking","text":"hm"}]},"session_id":"` + sid + `"}`, "thinking"},
		{"plain user text", `{"type":"user","message":{"content":"hello"},"session_id":"` + sid + `"}`, "user_text"},
		{"other system subtype", `{"type":"system","subtype":"hook_started","session_id":"` + sid + `"}`, "hook_started"},
		{"assistant without content", `{"type":"assistant","message":{},"session_id":"` + sid + `"}`, ""},
		{"user text block", `{"type":"user","message":{"content":[{"type":"text","text":"hi"}]},"session_id":"` + sid + `"}`, "user_text"},
		{"user message not an object", `{"type":"user","message":"x","session_id":"` + sid + `"}`, ""},
	}
	for _, c := range cases {
		evs, err := ParseClaudeLine([]byte(c.line))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(evs) != 1 || evs[0].Kind != KindOther || evs[0].Subtype != c.subtype {
			t.Fatalf("%s = %+v, want one other event with subtype %q", c.name, evs, c.subtype)
		}
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": a permission denial is recognised whether it comes as its own line type or as a system line.
func TestParseClaudeTopLevelPermissionDenied(t *testing.T) {
	line := `{"type":"permission_denied","tool_name":"Read","session_id":"` + sid + `"}`
	evs, err := ParseClaudeLine([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Kind != KindPermissionDenied || evs[0].ToolName != "Read" {
		t.Fatalf("top-level permission denied = %+v", evs)
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": a usage-limit line is a retry even when it names no retry subtype.
func TestParseClaudeUsageLimitAloneIsARetry(t *testing.T) {
	line := `{"type":"system","usage_limit":{"resets_at":"2026-12-22T21:00:00Z"},"session_id":"` + sid + `"}`
	evs, err := ParseClaudeLine([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Kind != KindRetry || evs[0].ResetsAt.IsZero() {
		t.Fatalf("usage limit alone = %+v, want a retry with its reset time", evs)
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": a reset time that cannot be read is left empty, not guessed.
func TestParseClaudeUnreadableResetTimeIsZero(t *testing.T) {
	for _, usage := range []string{`{"resets_at":"tomorrow"}`, `{"resets_at":true}`} {
		line := `{"type":"system","subtype":"api_retry","usage_limit":` + usage + `,"session_id":"` + sid + `"}`
		evs, err := ParseClaudeLine([]byte(line))
		if err != nil {
			t.Fatal(err)
		}
		if len(evs) != 1 || evs[0].Kind != KindRetry || !evs[0].ResetsAt.IsZero() {
			t.Fatalf("usage %s = %+v, want a retry with a zero reset time", usage, evs)
		}
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": a tool result whose content cannot be read carries no text rather than failing the line.
func TestParseClaudeUnreadableToolResultTextIsEmpty(t *testing.T) {
	line := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_03","content":42,"is_error":false}]},"session_id":"` + sid + `"}`
	evs, err := ParseClaudeLine([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Kind != KindToolResult || evs[0].Text != "" {
		t.Fatalf("unreadable result content = %+v", evs)
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": a field of the wrong type is left empty and the line is still read, with its raw text kept.
func TestParseClaudeWrongTypedFieldKeepsTheLine(t *testing.T) {
	cases := []string{
		`{"type":"rate_limit_event","result":7}`,
		`{"type":"result","subtype":"success","total_cost_usd":"0.5"}`,
		`{"type":"result","subtype":"success","is_error":"false"}`,
		`{"type":"system","subtype":"init","session_id":5}`,
		`{"type":7}`,
	}
	for _, line := range cases {
		evs, err := ParseClaudeLine([]byte(line))
		if err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		if len(evs) != 1 || string(evs[0].Raw) != line {
			t.Fatalf("%s = %+v, want one event with the raw line", line, evs)
		}
	}
}

// Source: docs/datawatch-definitions.md, "### Headless event": a system line whose usage limit is not an object is not a retry.
func TestParseClaudeNullUsageLimitIsNotARetry(t *testing.T) {
	line := `{"type":"system","subtype":"hook_started","usage_limit":null,"session_id":"` + sid + `"}`
	evs, err := ParseClaudeLine([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Kind != KindOther {
		t.Fatalf("null usage limit = %+v, want one other event", evs)
	}
}
