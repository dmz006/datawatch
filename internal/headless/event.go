package headless

import (
	"encoding/json"
	"errors"
	"time"
)

type Kind string

const (
	KindInit             Kind = "init"
	KindText             Kind = "text"
	KindToolUse          Kind = "tool_use"
	KindToolResult       Kind = "tool_result"
	KindPartial          Kind = "partial"
	KindRetry            Kind = "retry"
	KindPermissionDenied Kind = "permission_denied"
	KindResult           Kind = "result"
	KindSettled          Kind = "settled"
	KindOther            Kind = "other"
)

var ErrNotJSON = errors.New("headless: line is not a JSON object")

type Event struct {
	Kind      Kind
	Type      string
	Subtype   string
	SessionID string
	Text      string
	ToolID    string
	ToolName  string
	ToolInput json.RawMessage
	IsError   bool
	ResetsAt  time.Time
	CostUSD   float64
	Raw       json.RawMessage
}
