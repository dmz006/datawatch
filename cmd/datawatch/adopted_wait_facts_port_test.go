package main

import (
	"context"
	"errors"
	"testing"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/session"
)

// Design piece 66, second read change 7: the adopted wait's facts port is the
// daemon's own read, so the wait is run here on the real session records.
func TestAdoptedFactsPortEndsTheWait(t *testing.T) {
	mgr, _ := adapterManager(t)
	a := &daemonSessions{mgr: mgr, cfg: config.DefaultConfig()}
	ports := autonomouspkg.AdoptedWaitPorts{
		NudgeAfter: time.Hour, StallAfter: time.Hour,
		Facts: a.adoptedFacts(context.Background()),
		Nudge: func(string) autonomouspkg.WorkerNudgeHooks { return autonomouspkg.WorkerNudgeHooks{} },
		Pause: func(context.Context) error { return errors.New("not done") },
	}
	for _, row := range []struct {
		id, out string
		add     bool
		rec     session.Session
		want    string
		wantIs  error
	}{
		{id: "wf01", out: "x\n", add: true, rec: session.Session{State: session.StateFailed, LaunchFailure: "refused"}, wantIs: autonomouspkg.ErrSessionKilledBeforeDelivery},
		{id: "wf02", out: "x\n", add: true, rec: session.Session{State: session.StateFailed, TerminalLost: true, TmuxSession: "cs-wf02"}, wantIs: autonomouspkg.ErrWorkerTerminalLost},
		{id: "wf03", out: "x\n", add: true, rec: session.Session{State: session.StateKilled, TmuxSession: "cs-wf03"}, want: "adopted session testhost-wf03 ended killed"},
		{id: "wf04", out: "DATAWATCH_COMPLETE: ok\n", add: true, rec: session.Session{State: session.StateWaitingInput, BackendFamily: "claude-code", TmuxSession: "cs-wf04"}},
		{id: "wf05", want: "adopted session testhost-wf05 no longer exists"},
	} {
		if row.add {
			adapterRecord(t, mgr, row.id, row.out, row.rec)
		}
		err := autonomouspkg.WaitAdopted(context.Background(), autonomouspkg.AdoptedWait{PRDID: "p", TaskID: "t", SessionID: "testhost-" + row.id}, ports)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if row.want != "" && got != row.want {
			t.Fatalf("case %s: WaitAdopted = %q, want %q", row.id, got, row.want)
		}
		if row.wantIs != nil && !errors.Is(err, row.wantIs) {
			t.Fatalf("case %s: WaitAdopted = %v, want %v", row.id, err, row.wantIs)
		}
		if row.want == "" && row.wantIs == nil && err != nil {
			t.Fatalf("case %s: WaitAdopted = %v, want nil", row.id, err)
		}
	}
	// Only a handle that names its backend family is ever nudged or found stalled.
	if h, _, ok := ports.Facts("testhost-wf04"); !ok || h.BackendFamily != "claude-code" {
		t.Fatalf("handle = %+v ok=%v, want the record's backend family", h, ok)
	}
}
