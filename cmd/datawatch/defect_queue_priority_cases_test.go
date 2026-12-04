package main

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

func (q *kindQueue) saved(id string) *autonomouspkg.PRD {
	q.t.Helper()
	q.open()
	prd, ok := q.amgr.Store().GetPRD(id)
	if !ok {
		q.t.Fatalf("automaton %s not saved", id)
	}
	return prd
}

func (q *kindQueue) wantSaved(id string, priority int, source string, fromIntake bool) {
	q.t.Helper()
	p := q.saved(id)
	if p.Priority != priority || p.PrioritySource != source || p.PriorityFromIntake != fromIntake {
		q.t.Fatalf("saved %s = %d %q from_intake %v, want %d %q %v",
			id, p.Priority, p.PrioritySource, p.PriorityFromIntake, priority, source, fromIntake)
	}
}

// Source: docs/howto/automata-defect-queue.md, "Leaving the priority out" (kind table; a given priority pins).
func TestDefectApplyPriorityEveryCase(t *testing.T) {
	type pin struct {
		priority   int
		source     string
		fromIntake bool
	}
	byTable := pin{80, "kind", false}
	intake40 := pin{40, "explicit", true}
	operator90 := pin{90, "explicit", false}
	cases := []struct {
		name     string
		start    pin
		n        int
		explicit bool
		rule     string
		want     pin
		untouch  bool
	}{
		{"unpinned takes an explicit 0", byTable, 0, true, "highest_member", pin{0, "explicit", true}, false},
		{"unpinned takes an explicit number", byTable, 95, true, "first_member", pin{95, "explicit", true}, false},
		{"unpinned stays with the table", pin{3, "kind", false}, 7, false, "highest_member", byTable, false},
		{"intake pin is lowered", intake40, 5, true, "highest_member", pin{5, "explicit", true}, false},
		{"intake pin moves under first_member", intake40, 95, true, "first_member", pin{95, "explicit", true}, false},
		{"intake pin leaves with its defect", intake40, 0, false, "highest_member", byTable, false},
		{"operator pin kept with nothing given", operator90, 95, false, "highest_member", operator90, true},
		{"operator pin not lowered", operator90, 10, true, "highest_member", operator90, true},
		{"operator pin not taken by an equal number", operator90, 90, true, "highest_member", operator90, true},
		{"operator pin raised by a higher defect", operator90, 91, true, "highest_member", pin{91, "explicit", true}, false},
		{"operator pin never raised under first_member", operator90, 91, true, "first_member", operator90, true},
	}
	q := newKindQueue(t, "")
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q.t = t
			prd, err := q.amgr.CreatePRD(fmt.Sprintf("case %d", i), t.TempDir(), "", "", autonomouspkg.EffortNormal)
			if err != nil {
				t.Fatal(err)
			}
			if err := q.amgr.SetPRDKind(prd.ID, autonomouspkg.PRDKindBug); err != nil {
				t.Fatal(err)
			}
			q.amgr.Store().MutatePRD(prd.ID, func(p *autonomouspkg.PRD) bool {
				p.Priority, p.PrioritySource, p.PriorityFromIntake = tc.start.priority, tc.start.source, tc.start.fromIntake
				return true
			})
			before := q.saved(prd.ID).UpdatedAt
			time.Sleep(2 * time.Millisecond)
			(&defectQueueBackend{amgr: q.amgr}).applyPriority(prd.ID, tc.n, tc.explicit, tc.rule)
			if after, _ := q.amgr.Store().GetPRD(prd.ID); tc.untouch && !after.UpdatedAt.Equal(before) {
				t.Fatal("a kept pin was written again")
			}
			q.wantSaved(prd.ID, tc.want.priority, tc.want.source, tc.want.fromIntake)
		})
	}
}

func TestDefectTinyFixKeepsAGivenPriority(t *testing.T) {
	q := newKindQueue(t, "")
	for _, tc := range []struct {
		id, priority string
		want         int
		source       string
		fromIntake   bool
	}{
		{"t0", `,"priority":0`, 0, "explicit", true},
		{"t7", `,"priority":7`, 7, "explicit", true},
		{"tn", ``, 80, "kind", false},
	} {
		code, out := defectDo(t, q.h, http.MethodPost, "/api/autonomous/defects/intake",
			`{"id":"`+tc.id+`","title":"flaky `+tc.id+`","project":"proj","files":["internal/x/x_test.go"],"kind":"test_only"`+tc.priority+`}`)
		if code != http.StatusOK || out["route"] != "tiny_fix" {
			t.Fatalf("intake %s = %d %v", tc.id, code, out)
		}
		q.wantSaved(out["batch_id"].(string), tc.want, tc.source, tc.fromIntake)
		q.open()
	}
}

func TestDefectBatchWithAMixUsesOnlyTheGivenOnes(t *testing.T) {
	for _, tc := range []struct {
		rule string
		want int
	}{{"highest_member", 40}, {"first_member", 5}} {
		t.Run(tc.rule, func(t *testing.T) {
			q := newKindQueue(t, tc.rule)
			q.file("d1", "")
			q.wantSaved(q.batch, 80, "kind", false)
			q.file("d2", "5")
			q.wantSaved(q.batch, 5, "explicit", true)
			q.file("d3", "40")
			q.wantSaved(q.batch, tc.want, "explicit", true)
			q.file("d4", "")
			q.wantSaved(q.batch, tc.want, "explicit", true)
		})
	}
}

func TestDefectBatchStartedWithAPriorityAndSplitMarks(t *testing.T) {
	q := newKindQueue(t, "")
	q.file("d1", "7")
	q.wantSaved(q.batch, 7, "explicit", true)
	q.file("d2", "")
	moved := q.split("d2")
	q.wantSaved(moved, 80, "kind", false)
	q.wantSaved(q.batch, 7, "explicit", true)
	var givenFlags []bool
	for _, st := range q.saved(moved).Story {
		givenFlags = append(givenFlags, st.DefectNoPriority)
	}
	if fmt.Sprint(givenFlags) != "[true false]" {
		t.Fatalf("saved stories of the split automaton say %v, want the defect without a priority first and the shared story", givenFlags)
	}
}

func TestDefectSplitOfAGivenDefectIsIntakesPin(t *testing.T) {
	q := newKindQueue(t, "")
	q.file("d1", "")
	q.pin(90)
	q.file("d2", "90")
	q.wantSaved(q.batch, 90, "explicit", false)
	moved := q.split("d2")
	q.wantSaved(moved, 90, "explicit", true)
	q.wantSaved(q.batch, 90, "explicit", false)
}

func TestDefectOperatorSetTakesThePinBackFromIntake(t *testing.T) {
	q := newKindQueue(t, "")
	q.file("d1", "40")
	q.pin(40)
	q.wantSaved(q.batch, 40, "explicit", false)
}

func TestDefectCLIIntakeSendsTheGivenNumber(t *testing.T) {
	calls := defectCLIServer(t, `{"route":"new_batch"}`)
	if err := runDefectCLI(t, "intake", "--title", "typo", "--project", "web", "--priority", "7"); err != nil {
		t.Fatal(err)
	}
	if got := (*calls)[0].body["priority"]; got != float64(7) {
		t.Fatalf("--priority 7 sent as %v", got)
	}
}
