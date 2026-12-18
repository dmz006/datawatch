package autonomous

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/config"
)

// Source: docs/operations.md, "Housekeeping repairs: reading the view".

// repairOnceHarness is a repair harness with a stored record and a refusal ledger, as the daemon wires them.
func repairOnceHarness(t *testing.T, dir, mode string, grace int, reps ...Repair) *repairHarness {
	t.Helper()
	h := &repairHarness{now: time.Unix(1000, 0), cfg: config.HousekeepingRepairsConfig{
		TaskChain: mode, AdvanceJudge: mode, GraceSeconds: &grace}}
	h.r = NewRepairer(RepairerHooks{
		Settings: func() config.HousekeepingRepairsConfig { return h.cfg },
		Log:      func(l string) { h.logs = append(h.logs, l) },
		Alert: func(n alerts.Notice) {
			title, _ := n.Text()
			h.alerts = append(h.alerts, title)
		},
		Now:       func() time.Time { return h.now },
		StorePath: filepath.Join(dir, "repairs.json"),
		Ledger:    NewRefusalLedger(dir),
	}, reps...)
	return h
}

func (h *repairHarness) passes(n int) {
	for i := 0; i < n; i++ {
		h.r.Run(context.Background())
		h.now = h.now.Add(time.Minute)
	}
}

func (h *repairHarness) wantCounts(t *testing.T, step string, records, logs, alerts int) {
	t.Helper()
	if len(h.r.Records()) != records || len(h.logs) != logs || len(h.alerts) != alerts {
		t.Fatalf("%s: records %d logs %d alerts %d, want %d %d %d: %+v", step,
			len(h.r.Records()), len(h.logs), len(h.alerts), records, logs, alerts, h.r.Records())
	}
}

// wantRefusal checks the one refusal ledger entry the unsafe case keeps.
func (h *repairHarness) wantRefusal(t *testing.T, reason string, repeats int) {
	t.Helper()
	l := h.r.hooks.Ledger.List()
	if len(l) != 1 || l[0].Reason != "skipped as unsafe: "+reason || l[0].Repeats != repeats {
		t.Fatalf("want reason %q seen %d times, got %+v", reason, repeats, l)
	}
}

func onceFindings() []RepairFinding {
	return []RepairFinding{
		{Subject: "a", Summary: "stuck"},
		{Subject: "b", Summary: "held", Unsafe: true, UnsafeReason: "has uncommitted work"},
	}
}

func TestRepairReportOnceThreePasses(t *testing.T) {
	f := &fakeRepair{group: RepairGroupTaskChain, findings: onceFindings()}
	h := repairOnceHarness(t, t.TempDir(), "report", 0, f)
	if got := h.r.Run(context.Background()); len(got) != 2 {
		t.Fatalf("first pass added %+v", got)
	}
	if got := h.r.Run(context.Background()); len(got) != 0 {
		t.Fatalf("second pass added %+v", got)
	}
	h.passes(1)
	h.wantCounts(t, "three passes", 2, 2, 1)
	h.wantRefusal(t, "has uncommitted work", 1)
	// The refusal hold running out is not news, though the ledger notes the case again.
	h.now = h.now.Add(RefusalRetryHold + time.Minute)
	h.passes(2)
	h.wantCounts(t, "after the hold", 2, 2, 1)
	h.wantRefusal(t, "has uncommitted work", 2)
}

func TestRepairReportOnceChangedCase(t *testing.T) {
	f := &fakeRepair{group: RepairGroupTaskChain, findings: []RepairFinding{{Subject: "a", Summary: "1 commit"}}}
	h := repairOnceHarness(t, t.TempDir(), "report", 0, f)
	h.passes(2)
	f.findings = []RepairFinding{{Subject: "a", Summary: "2 commits"}}
	h.passes(2)
	h.wantCounts(t, "found changed", 2, 2, 0)
	f.findings = []RepairFinding{{Subject: "a", Summary: "2 commits", Unsafe: true, UnsafeReason: "dirty"}}
	h.passes(2)
	h.wantCounts(t, "kind changed", 3, 3, 1)
	f.findings = []RepairFinding{{Subject: "a", Summary: "2 commits", Unsafe: true, UnsafeReason: "no worktree"}}
	h.passes(2)
	h.wantCounts(t, "done changed", 4, 4, 1)
	h.wantRefusal(t, "no worktree", 2)
	h.r.records[3].Kind = RepairDid
	h.passes(2)
	h.wantCounts(t, "kind alone changed", 5, 5, 1)
}

func TestRepairReportOnceGoneThenBack(t *testing.T) {
	f := &fakeRepair{group: RepairGroupTaskChain, findings: onceFindings()}
	h := repairOnceHarness(t, t.TempDir(), "report", 0, f)
	h.passes(2)
	f.findings = nil
	h.passes(2)
	h.wantCounts(t, "gone", 2, 2, 1)
	// Back well inside the refusal hold: the unsafe case is a new one too.
	f.findings = onceFindings()
	h.passes(2)
	h.wantCounts(t, "back", 4, 4, 1)
}

func TestRepairReportOnceAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	f := &fakeRepair{group: RepairGroupTaskChain, findings: onceFindings()}
	repairOnceHarness(t, dir, "report", 0, f).passes(1)

	h := repairOnceHarness(t, dir, "report", 90, f)
	h.now = h.now.Add(RefusalRetryHold + time.Hour)
	h.passes(4) // the first two passes are inside the grace time
	h.wantCounts(t, "restart", 2, 0, 0)

	f.findings = nil
	h.passes(1)
	f.findings = onceFindings()
	h.passes(4)
	h.wantCounts(t, "gone and back after a restart", 4, 2, 0)
}

func TestRepairReportOnceThenOnRepairs(t *testing.T) {
	f := &fakeRepair{group: RepairGroupTaskChain, findings: []RepairFinding{{Subject: "a", Summary: "stuck"}}}
	h := repairOnceHarness(t, t.TempDir(), "report", 0, f)
	h.passes(3)
	h.cfg.TaskChain = "on"
	h.passes(1)
	if len(f.applied) != 1 {
		t.Fatalf("on did not repair at once: %v", f.applied)
	}
	h.passes(2)
	if len(f.applied) != 3 {
		t.Fatalf("on must try every pass: %v", f.applied)
	}
	h.wantCounts(t, "on", 4, 4, 0)
	h.cfg.TaskChain = "report"
	h.passes(2)
	h.wantCounts(t, "report again", 5, 5, 0)
}

// A group switched off makes no pass, so its cases have not gone away.
func TestRepairReportOnceOffIsNotGone(t *testing.T) {
	f := &fakeRepair{group: RepairGroupTaskChain, findings: onceFindings()}
	h := repairOnceHarness(t, t.TempDir(), "report", 0, f)
	h.passes(1)
	h.cfg.TaskChain = "off"
	h.passes(1)
	h.cfg.TaskChain = "report"
	h.passes(1)
	h.wantCounts(t, "off and back", 2, 2, 1)
}

func TestRepairReportOnceTwoRepairsOfOneGroup(t *testing.T) {
	f1 := &fakeRepair{group: RepairGroupTaskChain, findings: []RepairFinding{{Subject: "a", Summary: "s"}}}
	f2 := &fakeRepair{group: RepairGroupTaskChain, findings: []RepairFinding{{Subject: "b", Summary: "s"}}}
	h := repairOnceHarness(t, t.TempDir(), "report", 0, f1, f2)
	h.passes(3)
	h.wantCounts(t, "two repairs", 2, 2, 0)
}

type cancellingRepair struct {
	*fakeRepair
	cancel context.CancelFunc
}

func (c cancellingRepair) Detect(ctx context.Context) []RepairFinding {
	if c.cancel != nil {
		c.cancel()
	}
	return c.fakeRepair.Detect(ctx)
}

func TestRepairReportOnceCutShortPassForgetsNothing(t *testing.T) {
	first := &cancellingRepair{fakeRepair: &fakeRepair{group: RepairGroupTaskChain}}
	second := &fakeRepair{group: RepairGroupTaskChain, findings: []RepairFinding{{Subject: "b", Summary: "s"}}}
	h := repairOnceHarness(t, t.TempDir(), "report", 0, first, second)
	h.passes(1)
	ctx, cancel := context.WithCancel(context.Background())
	first.cancel = cancel
	h.r.Run(ctx)
	first.cancel = nil
	h.passes(1)
	h.wantCounts(t, "cut short", 1, 1, 0)
}

// A failed repair stays held for the refusal time, gone and back or not: acting is unchanged.
func TestRepairReportOnceKeepsTheFailedHold(t *testing.T) {
	f := &fakeRepair{group: RepairGroupTaskChain, findings: []RepairFinding{{Subject: "a", Summary: "s"}}, err: context.DeadlineExceeded}
	h := repairOnceHarness(t, t.TempDir(), "on", 0, f)
	h.passes(1)
	findings := f.findings
	f.findings = nil
	h.passes(1)
	f.findings = findings
	h.passes(1)
	if len(f.applied) != 1 {
		t.Fatalf("a failed repair was tried again inside its hold: %v", f.applied)
	}
}

// Source: review RV-FX-FX-FIX-REPAIR-REPORT-ONCE, change 2: a skip right after a failed repair is news.
func TestRepairReportOnceFirstSkipAfterFailedRepairAlerts(t *testing.T) {
	f := &fakeRepair{group: RepairGroupTaskChain, err: errors.New("boom"),
		findings: []RepairFinding{{Subject: "a", Summary: "stuck"}}}
	h := repairOnceHarness(t, t.TempDir(), "on", 0, f)
	h.passes(1)
	h.wantCounts(t, "failed repair", 1, 1, 0)
	f.findings = []RepairFinding{{Subject: "a", Summary: "stuck", Unsafe: true, UnsafeReason: "has uncommitted work"}}
	h.passes(2)
	h.wantCounts(t, "first skip after a failed repair", 2, 2, 1)
}
