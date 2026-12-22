package headless

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type claudeLine struct {
	Type      string          `json:"type"`
	Subtype   string          `json:"subtype"`
	SessionID string          `json:"session_id"`
	ToolName  string          `json:"tool_name"`
	Result    string          `json:"result"`
	CostUSD   float64         `json:"total_cost_usd"`
	IsError   bool            `json:"is_error"`
	Message   json.RawMessage `json:"message"`
	Event     json.RawMessage `json:"event"`
	Usage     json.RawMessage `json:"usage_limit"`
}

type claudeBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

func ParseClaudeLine(line []byte) ([]Event, error) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil || fields == nil {
		return nil, fmt.Errorf("%w (length %d)", ErrNotJSON, len(trimmed))
	}
	cl := claudeLine{
		Type:      field[string](fields, "type"),
		Subtype:   field[string](fields, "subtype"),
		SessionID: field[string](fields, "session_id"),
		ToolName:  field[string](fields, "tool_name"),
		Result:    field[string](fields, "result"),
		CostUSD:   field[float64](fields, "total_cost_usd"),
		IsError:   field[bool](fields, "is_error"),
		Message:   fields["message"],
		Event:     fields["event"],
		Usage:     fields["usage_limit"],
	}
	raw := append(json.RawMessage(nil), trimmed...)
	base := Event{Type: cl.Type, Subtype: cl.Subtype, SessionID: cl.SessionID, Raw: raw}
	with := func(e Event) Event {
		e.Type, e.SessionID, e.Raw = base.Type, base.SessionID, raw
		if e.Subtype == "" {
			e.Subtype = base.Subtype
		}
		return e
	}
	switch cl.Type {
	case "system":
		return parseSystem(cl, with), nil
	case "assistant":
		return parseBlocks(cl.Message, with, func(b claudeBlock) Event {
			switch b.Type {
			case "text":
				return Event{Kind: KindText, Text: b.Text}
			case "tool_use":
				return Event{Kind: KindToolUse, ToolID: b.ID, ToolName: b.Name, ToolInput: b.Input}
			}
			return Event{Kind: KindOther, Subtype: b.Type, Text: b.Text}
		}), nil
	case "user":
		if isPlainUserText(cl.Message) {
			return []Event{with(Event{Kind: KindOther, Subtype: "user_text"})}, nil
		}
		return parseBlocks(cl.Message, with, func(b claudeBlock) Event {
			if b.Type == "tool_result" {
				return Event{Kind: KindToolResult, ToolID: b.ToolUseID, IsError: b.IsError, Text: blockText(b.Content)}
			}
			return Event{Kind: KindOther, Subtype: "user_text"}
		}), nil
	case "stream_event":
		var ev struct {
			Delta struct {
				Text string `json:"text"`
			} `json:"delta"`
		}
		_ = json.Unmarshal(cl.Event, &ev)
		return []Event{with(Event{Kind: KindPartial, Text: ev.Delta.Text})}, nil
	case "result":
		return []Event{with(Event{Kind: KindResult, Text: cl.Result, CostUSD: cl.CostUSD,
			IsError: cl.IsError || cl.Subtype != "success"})}, nil
	case "permission_denied":
		return []Event{with(Event{Kind: KindPermissionDenied, ToolName: cl.ToolName})}, nil
	}
	return []Event{with(Event{Kind: KindOther})}, nil
}

func parseSystem(cl claudeLine, with func(Event) Event) []Event {
	switch {
	case cl.Subtype == "init":
		return []Event{with(Event{Kind: KindInit})}
	case cl.Subtype == "api_retry" || isUsageLimit(cl.Usage):
		return []Event{with(Event{Kind: KindRetry, ResetsAt: resetTime(cl.Usage)})}
	case cl.Subtype == "permission_denied":
		return []Event{with(Event{Kind: KindPermissionDenied, ToolName: cl.ToolName})}
	}
	return []Event{with(Event{Kind: KindOther})}
}

func parseBlocks(message json.RawMessage, with func(Event) Event, conv func(claudeBlock) Event) []Event {
	var msg struct {
		Content []claudeBlock `json:"content"`
	}
	_ = json.Unmarshal(message, &msg)
	if len(msg.Content) == 0 {
		return []Event{with(Event{Kind: KindOther})}
	}
	out := make([]Event, 0, len(msg.Content))
	for _, b := range msg.Content {
		out = append(out, with(conv(b)))
	}
	return out
}

func field[T any](fields map[string]json.RawMessage, key string) T {
	var v T
	_ = json.Unmarshal(fields[key], &v)
	return v
}

func isUsageLimit(usage json.RawMessage) bool {
	var obj map[string]json.RawMessage
	_ = json.Unmarshal(usage, &obj)
	return obj != nil
}

func resetTime(usage json.RawMessage) time.Time {
	var u struct {
		ResetsAt json.RawMessage `json:"resets_at"`
	}
	if json.Unmarshal(usage, &u) != nil {
		return time.Time{}
	}
	var s string
	if json.Unmarshal(u.ResetsAt, &s) == nil {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t
		}
		return time.Time{}
	}
	var sec int64
	if json.Unmarshal(u.ResetsAt, &sec) == nil {
		return time.Unix(sec, 0)
	}
	return time.Time{}
}

func blockText(content json.RawMessage) string {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s
	}
	var blocks []claudeBlock
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	texts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		texts = append(texts, b.Text)
	}
	return strings.Join(texts, "\n")
}

func isPlainUserText(message json.RawMessage) bool {
	var msg struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(message, &msg) != nil {
		return false
	}
	var text string
	return json.Unmarshal(msg.Content, &text) == nil
}
