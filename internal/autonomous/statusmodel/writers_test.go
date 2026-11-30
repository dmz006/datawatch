package statusmodel_test

// Many waits are stored as free text, which no constant names. This file reads
// the source for every place that writes such a text.

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
	sm "github.com/dmz006/datawatch/internal/autonomous/statusmodel"
)

const repoRoot = "../../.."

// scanSet says which kinds of writer to look for in one file.
type scanSet struct {
	// calls are function names whose last argument is a wait text.
	calls []string
	// fields are field names that hold a wait text.
	fields []string
	// returns are functions whose returned text is a wait reason.
	returns []string
	// gates: every "return true, <text>" of a function named *Backpressure,
	// and every capacity option named *Backpressure that is wired.
	gates bool
}

func scanSetFor(rel string) scanSet {
	s := scanSet{calls: []string{"setWaiting", "setPRDWaitReason"}, fields: []string{"WaitReason"}}
	switch {
	case rel == "internal/inference/model_load.go":
		s.calls = append(s.calls, "wait")
	case strings.HasPrefix(rel, "internal/capacity/"):
		s.fields = append(s.fields, "reason")
		s.returns = []string{"blockReasonLocked", "rateBlockLocked", "adoptionPendingLocked", "resolveLocked"}
	case strings.HasPrefix(rel, "cmd/datawatch/"):
		s.gates = true
	}
	return s
}

func render(fset *token.FileSet, e ast.Expr) string {
	var b bytes.Buffer
	_ = printer.Fprint(&b, fset, e)
	return strings.Join(strings.Fields(b.String()), " ")
}

func isEmptyString(e ast.Expr) bool {
	l, ok := e.(*ast.BasicLit)
	return ok && l.Kind == token.STRING && (l.Value == `""` || l.Value == "``")
}

// textOf words one written value. For a plain variable it adds everything the
// enclosing function assigns to it, so that a new text put into a variable
// that is already written changes the site.
func textOf(fset *token.FileSet, fn ast.Node, e ast.Expr) string {
	id, ok := e.(*ast.Ident)
	if !ok {
		return render(fset, e)
	}
	from := map[string]bool{}
	ast.Inspect(fn, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			for i, l := range x.Lhs {
				if li, ok := l.(*ast.Ident); ok && li.Name == id.Name {
					r := x.Rhs[0]
					if len(x.Rhs) == len(x.Lhs) {
						r = x.Rhs[i]
					}
					if !isEmptyString(r) {
						from[x.Tok.String()+" "+render(fset, r)] = true
					}
				}
			}
		case *ast.ValueSpec:
			for i, name := range x.Names {
				if name.Name == id.Name && i < len(x.Values) {
					from["var "+render(fset, x.Values[i])] = true
				}
			}
		case *ast.Field:
			for _, name := range x.Names {
				if name.Name == id.Name {
					from["param"] = true
				}
			}
		}
		return true
	})
	var list []string
	for s := range from {
		list = append(list, s)
	}
	sort.Strings(list)
	return id.Name + " [" + strings.Join(list, " | ") + "]"
}

// writeSites returns the wait text writers of one parsed file.
func writeSites(fset *token.FileSet, rel string, f *ast.File) []string {
	want := scanSetFor(rel)
	var out []string
	for _, d := range f.Decls {
		name := "(package)"
		if fn, ok := d.(*ast.FuncDecl); ok {
			name = fn.Name.Name
		}
		add := func(kind string, e ast.Expr) {
			if !isEmptyString(e) {
				out = append(out, rel+" "+name+": "+kind+" "+textOf(fset, d, e))
			}
		}
		ast.Inspect(d, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				for i, l := range x.Lhs {
					if sel, ok := l.(*ast.SelectorExpr); ok && slices.Contains(want.fields, sel.Sel.Name) {
						r := x.Rhs[0]
						if len(x.Rhs) == len(x.Lhs) {
							r = x.Rhs[i]
						}
						add("sets "+sel.Sel.Name, r)
					}
				}
			case *ast.KeyValueExpr:
				if k, ok := x.Key.(*ast.Ident); ok {
					if slices.Contains(want.fields, k.Name) {
						add("sets "+k.Name, x.Value)
					}
					if want.gates && strings.HasSuffix(k.Name, "Backpressure") {
						add("wires "+k.Name, x.Value)
					}
				}
			case *ast.CallExpr:
				called := ""
				switch c := x.Fun.(type) {
				case *ast.Ident:
					called = c.Name
				case *ast.SelectorExpr:
					called = c.Sel.Name
				}
				if slices.Contains(want.calls, called) && len(x.Args) > 0 {
					add("calls "+called, x.Args[len(x.Args)-1])
				}
			case *ast.ReturnStmt:
				if len(x.Results) == 0 {
					break
				}
				last := x.Results[len(x.Results)-1]
				if slices.Contains(want.returns, name) {
					add("returns", last)
				}
				if want.gates && strings.HasSuffix(name, "Backpressure") && len(x.Results) == 2 {
					if first, ok := x.Results[0].(*ast.Ident); ok && first.Name == "true" {
						add("gate returns", last)
					}
				}
			}
			return true
		})
	}
	return out
}

// readWriteSites returns every wait text writer under internal and cmd.
func readWriteSites(t *testing.T) []string {
	t.Helper()
	found := map[string]bool{}
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(repoRoot, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if n := d.Name(); n == "testdata" || n == "node_modules" || n == "statusmodel" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			rel := filepath.ToSlash(strings.TrimPrefix(path, repoRoot+string(filepath.Separator)))
			for _, s := range writeSites(fset, rel, f) {
				found[s] = true
			}
			return nil
		})
		if err != nil {
			t.Fatalf("read %s: %v", top, err)
		}
	}
	var out []string
	for s := range found {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// ---- the list of known writers ------------------------------------------

// writer says what one site writes: the causes its texts classify as, and the
// levels that must have a row for each. A site that only passes on a text
// another site made has no cause and says why.
type writer struct {
	levels []sm.Level
	causes []sm.Cause
	copyOf string
}

var (
	onTask       = []sm.Level{sm.LevelTask}
	onAutomaton  = []sm.Level{sm.LevelAutomaton}
	onMember     = []sm.Level{sm.LevelMember}
	onTaskOrPlan = []sm.Level{sm.LevelTask, sm.LevelAutomaton}
)

func waits(levels []sm.Level, values ...autonomous.WaitCause) writer {
	w := writer{levels: levels}
	for _, v := range values {
		w.causes = append(w.causes, sm.Cause{Set: sm.CauseWait, Value: string(v)})
	}
	return w
}

func other(levels []sm.Level, set sm.CauseSet, values ...string) writer {
	w := writer{levels: levels}
	for _, v := range values {
		w.causes = append(w.causes, sm.Cause{Set: set, Value: v})
	}
	return w
}

func passesOn(what string) writer { return writer{copyOf: what} }

// knownWriters is every place that writes a wait text. A new place, or a new
// text assigned to a variable one of them writes, fails
// TestEveryWaitTextWriterIsListed until it is listed here with a cause that
// has a row.
var knownWriters = map[string]writer{
	`cmd/datawatch/burn_guard_pace_wiring.go paceHoldBackpressure: gate returns autonomous.BackoffGateWaitPrefix + why`:                                                                  waits(onTaskOrPlan, autonomous.WaitCauseBackoff),
	`cmd/datawatch/capacity_backoff_reserve.go backoffReserveBackpressure: gate returns autonomouspkg.BackoffGateWaitPrefix + why`:                                                       waits(onTaskOrPlan, autonomous.WaitCauseBackoff),
	`cmd/datawatch/capacity_backoff_reserve.go backoffReserveBackpressure: gate returns reason [:= gate.Admit(backend, role, held)]`:                                                     waits(onTaskOrPlan, autonomous.WaitCauseBackoff),
	`cmd/datawatch/capacity_wiring.go backoffBackpressure: gate returns autonomous.BackoffGateWaitPrefix + why`:                                                                          waits(onTaskOrPlan, autonomous.WaitCauseBackoff),
	`cmd/datawatch/capacity_wiring.go gpuNodeBackpressure: gate returns fmt.Sprintf("%s%.0f%s%d%%)", autonomous.GPUGateWaitPrefix, u, autonomous.GPUGateWaitInfix, limit)`:               waits(onTaskOrPlan, autonomous.WaitCauseGPUBusy),
	`cmd/datawatch/capacity_wiring.go sharedNodeBackpressure: gate returns autonomous.SharedNodeGateWaitPrefix + why`:                                                                    waits(onTaskOrPlan, autonomous.WaitCauseSharedNode),
	`cmd/datawatch/capacity_wiring.go wireCapacity: wires AutonomousBackpressure budgetBackpressure(autonomousBudget)`:                                                                   waits(onTaskOrPlan, autonomous.WaitCauseBudget),
	`cmd/datawatch/capacity_wiring.go wireCapacity: wires AutonomousModelBackpressure backoffBackpressure(autonomousBackoff)`:                                                            waits(onTaskOrPlan, autonomous.WaitCauseBackoff),
	`cmd/datawatch/capacity_wiring.go wireCapacity: wires Backpressure backpressure [:= gpuNodeBackpressure(func() int { return cfg.Autonomous.CapacityGPUUtilPct }, &gpuMu, gpuUtil)]`:  waits(onTaskOrPlan, autonomous.WaitCauseGPUBusy),
	`cmd/datawatch/capacity_wiring.go wireCapacity: wires HeldBackpressure sharedNodeBackpressure()`:                                                                                     waits(onTaskOrPlan, autonomous.WaitCauseSharedNode),
	`cmd/datawatch/capacity_wiring.go wireCapacity: wires RoleBackpressure paceHoldBackpressure(burnGuardPaceHolds, backoffReserveBackpressure(autonomousBackoff, backoffReserve))`:      waits(onTaskOrPlan, autonomous.WaitCauseBackoff),
	`internal/autonomous/attempt_cap.go attemptCapGate: sets WaitReason reason [:= attemptBackoffWaitReason(total+1, *until)]`:                                                           waits(onTask, autonomous.WaitCauseAttemptBackoff),
	`internal/autonomous/automation_budget_admit.go waitAutomationBudget: calls setWaiting reason [:= m.automationBudgetHold(prd) | = m.automationBudgetHold(prd)]`:                      waits(onTask, autonomous.WaitCauseAutomationBudget),
	`internal/autonomous/automation_status.go activeCursorSummaries: sets WaitReason DecisionWaitReason []`:                                                                              other(onMember, sm.CauseCursor, autonomous.CursorStatusWaitingForOperator),
	`internal/autonomous/automation_status.go activeCursorSummaries: sets WaitReason SlotWaitReason []`:                                                                                  other(onMember, sm.CauseCursor, autonomous.CursorStatusWaitingForSlot),
	`internal/autonomous/automation_status.go activeCursorSummaries: sets WaitReason stageWaitReason(stage)`:                                                                             other(onMember, sm.CauseCursor, autonomous.CursorStatusWaitingForStage),
	`internal/autonomous/await_decision.go parkOnDecision: calls setWaiting reason [:= AwaitDecisionWaitReasonFor(questionID)]`:                                                          waits(onTask, autonomous.WaitCauseAwaitDecision),
	`internal/autonomous/await_external.go AwaitExternal: calls setWaiting AwaitExternalWaitReasonFor(condition)`:                                                                        waits(onTask, autonomous.WaitCauseAwaitExternal),
	`internal/autonomous/capacity.go acquireLease: calls setWaiting reason [= nameRequestedPool(reason, m.waitReqPoolsNow(t.ID)) | param]`:                                               passesOn("the ledger wait reason of a worker or verifier"),
	`internal/autonomous/capacity.go capacityRetrySpawn: calls setWaiting reason [= err.Error() | = m.globalCooldownReason()]`:                                                           waits(onTask, autonomous.WaitCauseSessionCap, autonomous.WaitCauseWorkspaceLock, autonomous.WaitCauseDaemonDraining, autonomous.WaitCauseGlobalCooldown),
	`internal/autonomous/capacity.go decomposeLeased: calls setPRDWaitReason reason [param]`:                                                                                             passesOn("the ledger wait reason of a planner"),
	`internal/autonomous/capacity.go setPRDWaitReason: sets WaitReason reason [param]`:                                                                                                   passesOn("its callers' text"),
	`internal/autonomous/capacity.go setWaiting: sets WaitReason reason [param]`:                                                                                                         passesOn("its callers' text"),
	`internal/autonomous/capacity.go waitPlannerUnpaused: calls setPRDWaitReason reason [:= b.Message()]`:                                                                                waits(onAutomaton, autonomous.WaitCauseOperatorPause),
	`internal/autonomous/decision_gate_hold.go holdTaskForDecision: sets WaitReason reason [:= decisionHoldSentence(holds)]`:                                                             passesOn("the decision gate's own sentence: the waiting_decision row words it"),
	`internal/autonomous/decision_line.go BuildDecisionLine: sets WaitReason t.WaitReason`:                                                                                               passesOn("a stored reason, for a view"),
	`internal/autonomous/executor.go executeOne: sets WaitReason ClaudeRetryHoldQuestion(t, currentBurnGuardLimits().RetryLimitClaude)`:                                                  waits(onTask, autonomous.WaitCauseClaudeRetryLimit),
	`internal/autonomous/infra_retry.go waitInfraRetry: sets WaitReason reason [:= infraRetryWaitReason(plan, at)]`:                                                                      waits(onTask, autonomous.WaitCauseInfraRetry),
	`internal/autonomous/lane_fill.go PlanLaneFill: sets WaitReason l.Occupant.WaitReason`:                                                                                               passesOn("the occupant's reason, for a view"),
	`internal/autonomous/lane_fill.go laneFillLaneStatusView: sets WaitReason l.Occupant.WaitReason`:                                                                                     passesOn("the occupant's reason, for a view"),
	`internal/autonomous/lane_fill_coordinator.go laneFillClassifyRunning: sets WaitReason d.Reason`:                                                                                     passesOn("the waiting-lane reason: its LaneOcc code has the row"),
	`internal/autonomous/lane_fill_verifier_wait.go laneFillVerifierWait: sets WaitReason reason [:= c.m.prdVerifierWait(o.PRDID)]`:                                                      other(onAutomaton, sm.CauseVerify, autonomous.VerifyStateWaitingForVerifier),
	`internal/autonomous/merge_hold.go mergeHold: sets WaitReason reason [:= m.mergeHoldReason(prd, t)]`:                                                                                 waits(onTask, autonomous.WaitCauseTaskMerge),
	`internal/autonomous/node_load.go awaitLeasedNode: calls setWaiting noNodeWaitReason(curBackend, curModel)`:                                                                          waits(onTask, autonomous.WaitCauseNoNodeLeased),
	`internal/autonomous/node_load.go loadOnNode: calls setWaiting reason [param]`:                                                                                                       passesOn("the node loader's text"),
	`internal/autonomous/pause_gate.go waitOperatorPauseIn: calls setWaiting reason [:= b.Message()]`:                                                                                    waits(onTask, autonomous.WaitCauseOperatorPause),
	`internal/autonomous/placement_admission.go placementAsk: calls setWaiting PlacementApprovalWaitReason []`:                                                                           waits(onTask, autonomous.WaitCausePlacementApproval),
	`internal/autonomous/planning_requeue.go requeuePlanningRun: calls setPRDWaitReason m.plannerWaitReason(newBackend, newModel, reason)`:                                               passesOn("the ledger wait reason of a planner"),
	`internal/autonomous/resume_slot.go readmitSession: calls setWaiting reason [= prefix + " — " + reason | param]`:                                                                     other(onTask, sm.CauseFact, sm.FactResumeAwaitingSlot),
	`internal/autonomous/task_visibility.go TaskVerifyingViews: sets WaitReason m.ReadableWaitSentence(reason)`:                                                                          other(onTask, sm.CauseVerify, autonomous.VerifyStateWaitingForVerifier),
	`internal/autonomous/tree_lock.go treeWritersLock: calls setWaiting "tree lock: " + reason`:                                                                                          waits(onTask, autonomous.WaitCauseTreeLock),
	`internal/capacity/ledger.go Snapshot: sets reason l.resolveLocked(w.req)`:                                                                                                           passesOn("the reason resolveLocked returns"),
	`internal/capacity/ledger.go adoptionPendingLocked: returns AdoptionPendingReason []`:                                                                                                waits(onTaskOrPlan, autonomous.WaitCauseAdoptionPending),
	`internal/capacity/ledger.go blockReasonLocked: returns fmt.Sprintf("pool %s backpressure: %s", p, why)`:                                                                             waits(onTaskOrPlan, autonomous.WaitCauseBackoff, autonomous.WaitCauseBudget, autonomous.WaitCauseGPUBusy, autonomous.WaitCauseSharedNode),
	`internal/capacity/ledger.go blockReasonLocked: returns fmt.Sprintf("pool %s full (%d/%d, held by %s)", p, l.usedLocked(p), lim, l.holdersLocked(p))`:                                waits(onTaskOrPlan, autonomous.WaitCausePoolFull),
	`internal/capacity/ledger.go blockReasonLocked: returns fmt.Sprintf("pool %s: last slot held for queued worker(s) %s", p, strings.Join(hs, ","))`:                                    waits(onTask, autonomous.WaitCauseSlotReserved),
	`internal/capacity/ledger.go blockReasonLocked: returns fmt.Sprintf("waiting for node %s: %d/%d engines in use, held by %s", name, l.usedLocked(p), lim, l.holdersLocked(p))`:        waits(onTaskOrPlan, autonomous.WaitCauseNodeBusy),
	`internal/capacity/ledger.go blockReasonLocked: returns fmt.Sprintf("waiting for node %s: %d/%d verifier slots in use, held by %s", name, l.usedLocked(p), lim, l.holdersLocked(p))`: waits(onTaskOrPlan, autonomous.WaitCauseNodeBusy),
	`internal/capacity/ledger.go blockReasonLocked: returns fmt.Sprintf("waiting for node %s: last slot held for queued worker(s) %s", name, strings.Join(hs, ","))`:                     waits(onTask, autonomous.WaitCauseNodeBusy),
	`internal/capacity/ledger.go blockReasonLocked: returns fmt.Sprintf("waiting for node %s: last verifier slot held for queued worker(s) %s", name, strings.Join(hs, ","))`:            waits(onTask, autonomous.WaitCauseNodeBusy),
	`internal/capacity/ledger.go blockReasonLocked: returns why [:= l.opt.AutonomousBackpressure(p) | := l.opt.AutonomousModelBackpressure(p, req.Model) | := l.opt.Backpressure(p) | := l.opt.HeldBackpressure(p, l.heldLocked(p), l.limits[p]) | := l.opt.RoleBackpressure(p, req.Role, l.heldByRoleLocked(p)) | := l.rateBlockLocked(p, now)]`: passesOn("a reason the other ledger sites make"),
	`internal/capacity/ledger.go dispatchLocked: sets reason why [:= l.resolveLocked(w.req)]`:                                            passesOn("the reason resolveLocked returns"),
	`internal/capacity/ledger.go resolveLocked: returns fmt.Sprintf("no eligible node among %s: all excluded", strings.Join(all, ", "))`: waits(onTaskOrPlan, autonomous.WaitCauseNoCandidateNode),
	`internal/capacity/ledger.go resolveLocked: returns fmt.Sprintf("waiting for node %s: %s", req.Node, why)`:                           waits(onTaskOrPlan, autonomous.WaitCauseNodeDrainedOrDenied),
	`internal/capacity/ledger.go resolveLocked: returns fmt.Sprintf("waiting for node %s: unhealthy: %s", req.Node, why)`:                waits(onTaskOrPlan, autonomous.WaitCauseNodeDrainedOrDenied),
	`internal/capacity/ledger.go resolveLocked: returns fmt.Sprintf("waiting for nodes %s: %s", strings.Join(names, ", "), inner)`:       waits(onTaskOrPlan, autonomous.WaitCauseNoCandidateNode, autonomous.WaitCauseNodeDrainedOrDenied),
	`internal/capacity/ledger.go resolveLocked: returns l.blockReasonLocked(req)`:                                                        passesOn("a reason the other ledger sites make"),
	`internal/capacity/ledger.go resolveLocked: returns why [:= l.adoptionPendingLocked() | := l.blockReasonLocked(bound) | := l.nodeGateLocked(name, req.Consumer) | := l.opt.NodeGate(req.Node, req.Consumer) | := l.opt.VerifierHeadroom(name) | := l.unhealthy.get(req.Node) | = strings.TrimPrefix(why, "waiting for node "+name+": ")]`: passesOn("a reason the other ledger sites make"),
	`internal/capacity/rate_ceiling.go rateBlockLocked: returns msg [+= fmt.Sprintf(", resets at %s", at.UTC().Format(time.RFC3339)) | := fmt.Sprintf("pool %s rate ceiling: %s %d/%d in %s", pool, d.name, d.used, d.ceil, c.Window)]`:                                                                                                       waits(onTaskOrPlan, autonomous.WaitCauseRateCeiling),
	`internal/inference/model_load.go Ensure: calls wait fmt.Sprintf("loading %s on node %s", target, node.Name)`:                                                                                                                                                                                                                             waits(onTask, autonomous.WaitCauseModelLoad),
	`internal/inference/model_load.go Ensure: calls wait fmt.Sprintf("pull of %s on node %s finished", target, node.Name)`:                                                                                                                                                                                                                    waits(onTask, autonomous.WaitCauseModelLoad),
	`internal/inference/model_load.go Ensure: calls wait fmt.Sprintf("pulling %s onto node %s", target, node.Name)`:                                                                                                                                                                                                                           waits(onTask, autonomous.WaitCauseModelLoad),
	`internal/inference/model_load.go Ensure: calls wait fmt.Sprintf("pulling %s onto node %s: %d%%", target, node.Name, int(p.Percent*100))`:                                                                                                                                                                                                 waits(onTask, autonomous.WaitCauseModelLoad),
	`internal/server/session_status_automaton.go buildSessionAutomatonDetail: sets WaitReason prd.WaitReason`:                                                                                                                                                                                                                                 passesOn("a stored or live reason, for a view"),
	`internal/server/session_status_automaton.go buildSessionAutomatonDetail: sets WaitReason task.WaitReason`:                                                                                                                                                                                                                                passesOn("a stored or live reason, for a view"),
	`internal/server/session_status_automaton.go fillAutomatonVisibility: sets WaitReason w.Reason`:                                                                                                                                                                                                                                           passesOn("a stored or live reason, for a view"),
}

// writerProblems lists the sites that are not listed, the listed sites that
// are gone, and the listed causes that have no row.
func writerProblems(sites []string, known map[string]writer, table []sm.Entry) []string {
	var out []string
	for _, s := range sites {
		if _, ok := known[s]; !ok {
			out = append(out, "a wait text is written with no row: "+s)
		}
	}
	for s, w := range known {
		if !slices.Contains(sites, s) {
			out = append(out, "listed writer is not in the source: "+s)
		}
		if w.copyOf != "" {
			continue
		}
		if len(w.causes) == 0 || len(w.levels) == 0 {
			out = append(out, "listed writer names no cause or no level: "+s)
		}
		for _, c := range w.causes {
			for _, level := range w.levels {
				if !has(table, func(e sm.Entry) bool { return e.Level == level && e.Cause == c }) {
					out = append(out, fmt.Sprintf("level %s has no row for cause %s %q written by %s", level, c.Set, c.Value, s))
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func TestEveryWaitTextWriterIsListed(t *testing.T) {
	sites := readWriteSites(t)
	if p := writerProblems(sites, knownWriters, sm.Table()); len(p) > 0 {
		t.Errorf("%d problems:\n%s", len(p), strings.Join(p, "\n"))
	}
}

// Each way a new wait can be written is found by the scan.
func TestWriterScanFindsNewWrites(t *testing.T) {
	cases := []struct{ name, file, src string }{
		{"field assignment", "internal/autonomous/x.go", `func f(t *T) { t.WaitReason = "waiting for the moon" }`},
		{"struct field", "internal/server/x.go", `func f() V { return V{WaitReason: "waiting for the moon"} }`},
		{"task helper", "internal/autonomous/x.go", `func f(m *M, t *T) { m.setWaiting(t, "waiting for the moon") }`},
		{"planner helper", "internal/autonomous/x.go", `func f(m *M) { m.setPRDWaitReason("a", "waiting for the moon") }`},
		{"new text in a written variable", "internal/autonomous/x.go",
			`func f(t *T, odd bool) { reason := known(); if odd { reason = "waiting for the moon" }; t.WaitReason = reason }`},
		{"node loader", "internal/inference/model_load.go", `func f(wait func(string)) { wait("waiting for the moon") }`},
		{"ledger reason", "internal/capacity/x.go", `func blockReasonLocked() string { return "waiting for the moon" }`},
		{"ledger waiter", "internal/capacity/x.go", `func f(w *W) { w.reason = "waiting for the moon" }`},
		{"daemon gate", "cmd/datawatch/x.go", `func moonBackpressure() (bool, string) { return true, "waiting for the moon" }`},
		{"gate wiring", "cmd/datawatch/x.go", `func f() O { return O{MoonBackpressure: moon("waiting for the moon")} }`},
	}
	for _, c := range cases {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, c.file, "package p\n"+c.src, 0)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := writeSites(fset, c.file, f)
		if !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "waiting for the moon") }) {
			t.Errorf("%s: not found, sites %q", c.name, got)
		}
		if len(writerProblems(got, map[string]writer{}, sm.Table())) == 0 {
			t.Errorf("%s: an unlisted writer is not refused", c.name)
		}
	}
	// A listed writer whose cause has no row is refused too.
	site := "internal/autonomous/x.go f: sets WaitReason moon"
	if len(writerProblems([]string{site}, map[string]writer{site: waits(onTask, "moon")}, sm.Table())) == 0 {
		t.Error("a listed cause with no row is not refused")
	}
}
