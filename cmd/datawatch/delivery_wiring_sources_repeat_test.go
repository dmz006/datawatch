package main

import (
	"context"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

type noStoredRequests struct{}

func (noStoredRequests) Has(context.Context, string) (bool, error) { return false, nil }

// 02-F007: a request source is idempotent by occurrence key (design piece 17).
func TestAnswerRequestSourceRecordsTheSameAnswerOnce(t *testing.T) {
	f := wireSourcesFixture(t, true)
	shadow := &shadowRequests{book: noStoredRequests{}, seen: map[string]bool{}}
	change := autonomouspkg.QuestionChange{
		Kind:     autonomouspkg.QuestionChangeAnswered,
		Question: autonomouspkg.Question{ID: "q-1", SessionID: "host1-ab12"},
		Answer:   &autonomouspkg.Answer{ID: "a-1", Quote: "go ahead"},
	}
	for range 2 {
		answerRequestSource(context.Background(), shadow, change)
	}
	if got := f.shadowRecords("answer"); got != 1 {
		t.Fatalf("the same answer twice recorded %d requests, want 1\nlog:\n%s", got, f.logs)
	}
	change.Question.SessionID = ""
	change.Answer = &autonomouspkg.Answer{ID: "a-2"}
	answerRequestSource(context.Background(), shadow, change)
	if got := f.shadowRecords("answer"); got != 1 {
		t.Fatalf("an answer for a question with no session was recorded: %d", got)
	}
}
