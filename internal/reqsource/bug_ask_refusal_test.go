package reqsource

import (
	"context"
	"errors"
	"testing"

	"github.com/dmz006/datawatch/internal/delivery"
)

func TestSrcBugAskRefusesBadInput(t *testing.T) {
	good := BugAskInput{IntakeRecordID: "rec-1", Number: 1, ProjectID: "p-1", ProjectDir: "/w/p", Title: "t", Summary: "s"}
	bad := map[string]func(*BugAskInput){
		"no intake record": func(in *BugAskInput) { in.IntakeRecordID = "" },
		"occurrence zero":  func(in *BugAskInput) { in.Number = 0 },
		"negative":         func(in *BugAskInput) { in.Number = -1 },
		"bad project":      func(in *BugAskInput) { in.ProjectID = "two words" },
		"bad record":       func(in *BugAskInput) { in.IntakeRecordID = "two words" },
	}
	for name, spoil := range bad {
		in := good
		spoil(&in)
		if _, err := BuildBugAsk(in); !errors.Is(err, delivery.ErrRequestInput) {
			t.Fatalf("%s: err = %v, want a refusal", name, err)
		}
		id, created, err := SaveBugAsk(context.Background(), nil, in)
		if err == nil || id != "" || created {
			t.Fatalf("%s: id=%q created=%v err=%v, want nothing saved", name, id, created, err)
		}
	}
}
