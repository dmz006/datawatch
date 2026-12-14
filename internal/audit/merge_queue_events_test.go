package audit

import (
	"strings"
	"testing"
	"time"
)

// Source: AGENT.md Audit Logging Rule: the queue's move line round-trips as JSON-lines.
func TestMergeQueueMoveAudit_JSONLines(t *testing.T) {
	l, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if err := l.Write(Entry{Actor: "autonomous", Action: ActionMergeQueueMove,
		Details: map[string]any{"entry_id": "e1", "from": "waiting", "to": "checking"}}); err != nil {
		t.Fatal(err)
	}
	got, err := l.Read(QueryFilter{Action: ActionMergeQueueMove})
	if err != nil || len(got) != 1 {
		t.Fatalf("read: %v %+v", err, got)
	}
	if got[0].Details["entry_id"] != "e1" || got[0].Details["to"] != "checking" {
		t.Fatalf("entry = %+v", got[0])
	}
}

// Source: AGENT.md Audit Logging Rule: its CEF line has its own signature and escaped values.
func TestMergeQueueMoveAudit_CEF(t *testing.T) {
	SetCEFVersionFn(func() string { return `9|0\1` })
	defer SetCEFVersionFn(func() string { return "v?" })
	line := FormatCEFLine(Entry{Timestamp: time.Now(), Actor: "a=b\r\nCEF:0|evil", Action: ActionMergeQueueMove,
		Details: map[string]any{"reason": "k=v\\w"}})
	if want := `CEF:0|datawatch|datawatch|9\|0\\1|104|MergeQueueMove|3|`; !strings.HasPrefix(line, want) {
		t.Fatalf("header = %q, want prefix %q", line, want)
	}
	if strings.ContainsAny(line, "\n\r") {
		t.Fatalf("raw newline survived: %q", line)
	}
	for _, want := range []string{`suser=a\=b\r\nCEF:0|evil`, `k\=v\\w`} {
		if !strings.Contains(line, want) {
			t.Errorf("line lacks %q: %q", want, line)
		}
	}
}
