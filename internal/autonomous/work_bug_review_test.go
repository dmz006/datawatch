package autonomous

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous/scan"
	"github.com/dmz006/datawatch/internal/config"
)

// twoStoryRig is a pauseWalkRig with stories A and B, one task each, and the
// named story guardrail judged by judge.
func twoStoryRig(t *testing.T, limit int, guardrail string, judge GuardrailFn) *pauseWalkRig {
	t.Helper()
	r := newPauseWalkRig(t, limit, []Task{{Title: "one", Spec: "do one"}}, nil)
	if err := r.m.Store().SetStories(r.id, []Story{
		{Title: "A", Tasks: []Task{{Title: "one", Spec: "do one"}}},
		{Title: "B", Tasks: []Task{{Title: "two", Spec: "do two"}}},
	}); err != nil {
		t.Fatal(err)
	}
	p, _ := r.m.Store().GetPRD(r.id)
	r.m.Store().WithLock(func() { p.Status = PRDApproved })
	if err := r.m.Store().SavePRD(p); err != nil {
		t.Fatal(err)
	}
	cfg := r.m.Config()
	cfg.PerStoryGuardrails = []string{guardrail}
	cfg.VerificationModel = "ollama/qwen3.8:27b"
	r.m.SetConfig(cfg)
	r.m.SetGuardrail(judge)
	return r
}

func judged(inv GuardrailInvocation, outcome, category string) (GuardrailVerdict, error) {
	return GuardrailVerdict{Guardrail: inv.Guardrail, Outcome: outcome, Category: category, Severity: "high", Summary: "judge says " + outcome, VerdictAt: time.Now()}, nil
}

// A story guardrail named rules-review writes a reason that reads like the
// completion review's. Re-judge reruns only that review, so it must refuse.
func TestRejudgeRefusesStoryRulesReviewBlock(t *testing.T) {
	r := twoStoryRig(t, 1, "rules-review", func(_ context.Context, inv GuardrailInvocation) (GuardrailVerdict, error) {
		if inv.Level == "story" {
			return judged(inv, "block", "policy")
		}
		return judged(inv, "pass", "")
	})
	if err := r.a.Run(r.id); err != nil {
		t.Fatalf("Run: %v", err)
	}
	r.runUntilExecutorExits(t)
	before, _ := r.m.Store().SnapshotPRD(r.id)
	if before.Status != PRDBlocked || !strings.HasPrefix(before.BlockedReason, "guardrail rules-review returned block") {
		t.Fatalf("run: status = %s reason = %q, want blocked by the story's rules-review", before.Status, before.BlockedReason)
	}
	if _, err := r.m.RejudgeCompletionGuardrail(context.Background(), r.id, "operator", ""); err == nil {
		t.Error("rejudge of a story block: want a refusal")
	}
	after, _ := r.m.Store().SnapshotPRD(r.id)
	if after.Status != PRDBlocked || after.BlockedReason != before.BlockedReason {
		t.Errorf("after rejudge: status = %s reason = %q, want the story block unchanged", after.Status, after.BlockedReason)
	}
}

// Only a story that still stands blocked owns the reason: an old story block
// that a later judgment passed does not stop a re-judge of the review's own.
func TestPassedStoryDoesNotOwnTheReviewBlock(t *testing.T) {
	block := GuardrailVerdict{Guardrail: "rules-review", Outcome: "block", Backend: "ollama", Summary: "same words"}
	prd := &PRD{BlockedReason: blockedReasonFor(block), Story: []Story{{Verdicts: []GuardrailVerdict{block}}}}
	if completionReviewBlock(prd) {
		t.Error("story still blocked: re-judge must not take the block")
	}
	prd.Story[0].Verdicts = append(prd.Story[0].Verdicts, GuardrailVerdict{Guardrail: "rules-review", Outcome: "pass"})
	if !completionReviewBlock(prd) {
		t.Error("story passed since: the review's own block must stay re-judgeable")
	}
}

// reviewBlockedRig is an Automaton its completion review blocked. outcome sets
// what the next judgments answer.
func reviewBlockedRig(t *testing.T, dirty map[string]string, guardrails []string, during func()) (*uncommittedRollupRig, *string) {
	t.Helper()
	outcome := "block"
	r := newUncommittedRollupRig(t, config.UncommittedWorkPolicyHold, dirty)
	cfg := r.m.Config()
	cfg.VerificationModel = "ollama/qwen3.8:27b"
	r.m.SetConfig(cfg)
	first := true
	r.m.SetGuardrail(func(_ context.Context, inv GuardrailInvocation) (GuardrailVerdict, error) {
		if inv.Guardrail == "ci-watch" {
			return judged(inv, "block", "policy")
		}
		if first {
			first = false
		} else if during != nil {
			during()
		}
		return judged(inv, outcome, "policy")
	})
	if err := os.WriteFile(filepath.Join(r.prd.ProjectDir, "AGENT.md"), []byte("rules"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.prd.PerPRDGuardrails = guardrails
	if err := r.m.Store().SavePRD(r.prd); err != nil {
		t.Fatal(err)
	}
	if got := r.run(t); got.Status != PRDBlocked || got.UncommittedWork != nil || !strings.Contains(got.BlockedReason, "rules-review") {
		t.Fatalf("setup: status = %s reason = %q, want blocked by the review", got.Status, got.BlockedReason)
	}
	return r, &outcome
}

// A hold, a cancel or a security stop that lands while a re-judge runs is not
// written over, whether the judge passes or blocks and whether it lands during
// the judgment or during the checks after it.
func TestRejudgeKeepsWhatLandedWhileItRan(t *testing.T) {
	const security = "security failure in dep (wf): advisory X"
	for _, act := range []string{"hold", "cancel", "security"} {
		for _, when := range []string{"judge passes", "judge blocks", "later check"} {
			for _, tree := range []string{"dirty", "clean"} {
				t.Run(act+"/"+when+"/"+tree, func(t *testing.T) {
					files := map[string]string{}
					if tree == "dirty" {
						files = dirtyFiles("internal/a.go")
					}
					var land func()
					landed := 0
					var during func()
					if when != "later check" {
						during = func() { land() }
					}
					guardrails := []string{"rules-review"}
					if when == "later check" {
						guardrails = append(guardrails, "ci-watch")
					}
					r, outcome := reviewBlockedRig(t, files, guardrails, during)
					if when == "later check" {
						wireCIWatch(t, r.m, true, func(context.Context) []CIWatchRun {
							land()
							return ciRun("completed", "success")
						}, nil)
					}
					land = func() {
						landed++
						var err error
						switch act {
						case "hold":
							_, err = r.m.Hold(r.prd.ID, HoldRequest{Reason: "operator holds"}, "operator")
						case "cancel":
							err = NewAPI(r.m).Cancel(r.prd.ID)
						case "security":
							rev, _ := r.m.Store().PRDRev(r.prd.ID)
							p, _ := r.m.Store().GetPRD(r.prd.ID)
							if _, ok := r.m.commitRollupStatus(p, PRDBlocked, rev, PRDBlocked, securityFailureBlockReason, security); !ok {
								t.Error("the security stop was not committed")
							}
						}
						if err != nil {
							t.Errorf("%s: %v", act, err)
						}
					}
					if when != "judge blocks" {
						*outcome = "pass"
					}
					if _, err := r.m.RejudgeCompletionGuardrail(context.Background(), r.prd.ID, "operator", ""); err == nil {
						t.Error("rejudge: want an error saying the Automaton changed")
					}
					if landed != 1 {
						t.Fatalf("%s landed %d times, want once", act, landed)
					}
					got, _ := r.m.Store().SnapshotPRD(r.prd.ID)
					want := map[string]PRDStatus{"hold": PRDHeld, "cancel": PRDCancelled, "security": PRDBlocked}[act]
					if got.Status != want {
						t.Errorf("status = %s, want %s kept", got.Status, want)
					}
					if act == "hold" && got.Hold == nil {
						t.Error("the hold record is gone")
					}
					if act == "security" && got.BlockedReason != security {
						t.Errorf("reason = %q, want the security stop kept", got.BlockedReason)
					}
					// A judgment that found the Automaton changed starts no
					// later check: no hold on files, no question.
					if when != "later check" && (got.UncommittedWork != nil || len(r.store.List(QuestionFilter{})) != 0) {
						t.Errorf("later checks ran: file hold = %v questions = %d", got.UncommittedWork != nil, len(r.store.List(QuestionFilter{})))
					}
					// A block verdict stays on the record all the same.
					if when == "judge blocks" {
						if n := countRejudgeVerdicts(got, "block"); n != 2 {
							t.Errorf("block verdicts on the record = %d, want 2", n)
						}
					}
				})
			}
		}
	}
}

func countRejudgeVerdicts(p *PRD, outcome string) int {
	n := 0
	for _, v := range p.Verdicts {
		if v.Guardrail == "rules-review" && v.Outcome == outcome {
			n++
		}
	}
	return n
}

// The pass is written once, in the guarded commit. A second unguarded write
// would double the records and could undo a cancel that landed in between.
func TestRejudgePassIsWrittenOnce(t *testing.T) {
	r, outcome := reviewBlockedRig(t, map[string]string{}, []string{"rules-review"}, nil)
	*outcome = "pass"
	out, err := r.m.RejudgeCompletionGuardrail(context.Background(), r.prd.ID, "operator", "")
	if err != nil || out.Status != PRDCompleted {
		t.Fatalf("rejudge: err = %v status = %v", err, out)
	}
	got, _ := r.m.Store().SnapshotPRD(r.prd.ID)
	decisions := 0
	for _, d := range got.Decisions {
		if d.Kind == "guardrail_rejudge" {
			decisions++
		}
	}
	if v := countRejudgeVerdicts(got, "pass"); v != 1 || decisions != 1 {
		t.Errorf("pass verdicts = %d, guardrail_rejudge decisions = %d, want 1 and 1", v, decisions)
	}
}

// A passing re-judge still runs the completion project rules.
func TestRejudgePassStillRunsProjectRules(t *testing.T) {
	r, outcome := reviewBlockedRig(t, map[string]string{}, []string{"rules-review"}, nil)
	cfg := r.m.Config()
	cfg.Scan.ProjectRules = []scan.ProjectRule{{ID: "prd-rule", Name: "prd-level check", Type: scan.RuleTypePresence,
		Granularity: scan.GranularityPRD, Severity: scan.SeverityError, Pattern: "nonexistent-prd.md"}}
	r.m.SetConfig(cfg)
	*outcome = "pass"
	out, err := r.m.RejudgeCompletionGuardrail(context.Background(), r.prd.ID, "operator", "")
	if err != nil {
		t.Fatalf("rejudge: %v", err)
	}
	if out.Status != PRDBlocked || !strings.Contains(out.BlockedReason, "project rules") {
		t.Fatalf("status = %s reason = %q, want blocked by the project rules", out.Status, out.BlockedReason)
	}
}

// A passing re-judge still watches CI.
func TestRejudgePassStillWatchesCI(t *testing.T) {
	r, outcome := reviewBlockedRig(t, map[string]string{}, []string{"rules-review", "ci-watch"}, nil)
	f := wireCIWatch(t, r.m, true, func(context.Context) []CIWatchRun { return ciRun("completed", "failure") }, nil)
	*outcome = "pass"
	out, err := r.m.RejudgeCompletionGuardrail(context.Background(), r.prd.ID, "operator", "")
	if err != nil {
		t.Fatalf("rejudge: %v", err)
	}
	if f.runsCalls.Load() == 0 || out.Status != PRDBlocked || !strings.Contains(out.BlockedReason, "CI watch") {
		t.Fatalf("CI listed %d times, status = %s reason = %q, want blocked by the CI watch", f.runsCalls.Load(), out.Status, out.BlockedReason)
	}
}

// pauseInRunSetup pauses the Automaton from the cross-seed step, which Run
// reaches after it has marked itself running and before anything starts.
func pauseInRunSetup(t *testing.T, r *pauseWalkRig) {
	t.Helper()
	p, _ := r.m.Store().GetPRD(r.id)
	r.m.Store().WithLock(func() { p.MemorySeed = MemorySeedConfig{Enabled: true, FromPRDs: []string{"x"}} })
	if err := r.m.Store().SavePRD(p); err != nil {
		t.Fatal(err)
	}
	r.m.SetMemoryCrossSeedFn(func(context.Context, string, string, string, int, []string) error {
		if _, err := r.a.Pause(r.id, "operator"); err != nil {
			t.Errorf("Pause: %v", err)
		}
		return nil
	})
}

func TestPauseDuringRunSetupLaunchesNothing(t *testing.T) {
	for name, limit := range map[string]int{"one at a time": 1, "pool": 2} {
		t.Run(name, func(t *testing.T) {
			r := newPauseWalkRig(t, limit, []Task{
				{Title: "one", Spec: "do one", ProjectDir: t.TempDir()},
				{Title: "two", Spec: "do two", ProjectDir: t.TempDir()},
			}, nil)
			pauseInRunSetup(t, r)
			r.runUntilExecutorExits(t) // the boot-resume scan is done
			if err := r.m.Run(context.Background(), r.id, r.a.spawnFn, r.a.verify); err != nil {
				t.Fatalf("Run: %v", err)
			}
			r.expect(t, "after pause", PRDPaused)
		})
	}
}

// A pause or hold that lands while one story is judged starts no judge for the
// next, and stands when that first judgment blocks.
func TestStopDuringStoryGuardrail(t *testing.T) {
	for _, tc := range []struct {
		name, first string
		hold        bool
		want        PRDStatus
	}{
		{"pause, first story passes", "pass", false, PRDPaused},
		{"pause, first story blocks", "block", false, PRDPaused},
		{"hold, first story blocks", "block", true, PRDHeld},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r *pauseWalkRig
			var judges atomic.Int32
			r = twoStoryRig(t, 1, "release-readiness", func(_ context.Context, inv GuardrailInvocation) (GuardrailVerdict, error) {
				if judges.Add(1) > 1 {
					return judged(inv, "block", "policy")
				}
				if _, err := r.a.Pause(r.id, "operator"); err != nil {
					t.Errorf("Pause: %v", err)
				}
				if tc.hold {
					if _, err := r.m.Hold(r.id, HoldRequest{Reason: "operator holds"}, "operator"); err != nil {
						t.Errorf("Hold: %v", err)
					}
				}
				return judged(inv, tc.first, "policy")
			})
			if err := r.a.Run(r.id); err != nil {
				t.Fatalf("Run: %v", err)
			}
			r.runUntilExecutorExits(t)
			r.expect(t, "after the stop", tc.want, "one", "two")
			if n := judges.Load(); n != 1 {
				t.Errorf("story judges started = %d, want 1", n)
			}
		})
	}
}

// A pause that lands while a story guardrail asks for corrective work keeps
// that work waiting: the run ends cleanly and does not start itself again.
func TestPauseBeforeCorrectiveRerun(t *testing.T) {
	var r *pauseWalkRig
	var once sync.Once
	r = twoStoryRig(t, 1, "release-readiness", func(_ context.Context, inv GuardrailInvocation) (GuardrailVerdict, error) {
		out := "pass"
		once.Do(func() {
			out = "block"
			if _, err := r.a.Pause(r.id, "operator"); err != nil {
				t.Errorf("Pause: %v", err)
			}
		})
		return judged(inv, out, "") // an empty category is content: auto-fixed
	})
	cfg := r.m.Config()
	cfg.ContentAutoFixEnabled = true
	r.m.SetConfig(cfg)
	r.runUntilExecutorExits(t) // the boot-resume scan is done
	if err := r.m.Run(context.Background(), r.id, r.a.spawnFn, r.a.verify); err != nil {
		t.Fatalf("Run: %v", err)
	}
	r.expect(t, "after pause", PRDPaused, "one", "two")
	s, _ := r.m.Store().SnapshotPRD(r.id)
	if n := len(s.Story[0].Tasks); n != 2 || s.Story[0].Tasks[1].Status == TaskCompleted {
		t.Fatalf("story A tasks = %+v, want a corrective task still waiting", s.Story[0].Tasks)
	}
}

// Two children paused at once, one resumed: the parent walks again, meets the
// other and must wait for it, not open a second child that runs its work.
func TestResumingOneChildLeavesTheOtherPaused(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxRecursionDepth = 3
	cfg.AutoApproveChildren = true
	cfg.MaxConcurrentTasks = 2
	m, err := NewManager(t.TempDir(), cfg, fakeDecompose)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.CreatePRD("spec", t.TempDir(), "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Store().SetStories(p.ID, []Story{{Title: "S", Tasks: []Task{
		{Title: "spawnA", Spec: "build child A", SpawnPRD: true, ProjectDir: t.TempDir()},
		{Title: "spawnB", Spec: "build child B", SpawnPRD: true, ProjectDir: t.TempDir()},
	}}}); err != nil {
		t.Fatal(err)
	}
	cur, _ := m.Store().GetPRD(p.ID)
	cur.Status = PRDApproved
	if err := m.Store().SavePRD(cur); err != nil {
		t.Fatal(err)
	}
	a := NewAPI(m)
	var mu sync.Mutex
	paused := map[string]bool{}
	a.SetExecutors(fakeSpawn, func(ctx context.Context, prd *PRD, k *Task) (VerificationResult, error) {
		if prd.ParentPRDID != "" {
			mu.Lock()
			first := !paused[prd.ID]
			paused[prd.ID] = true
			mu.Unlock()
			if first {
				if _, err := a.Pause(prd.ID, "operator"); err != nil {
					t.Errorf("pause child: %v", err)
				}
			}
		}
		return fakeVerify(ctx, prd, k)
	})
	t.Cleanup(func() { _ = a.WaitIdle(5 * time.Second) })
	statuses := func() (out []string) {
		for _, c := range m.Store().ListChildPRDs(p.ID) {
			st, _ := a.prdStatus(c.ID)
			out = append(out, string(st))
		}
		slices.Sort(out)
		return out
	}
	// settled waits for every executor to end by itself, the relaunch a
	// completed child causes included.
	settled := func() {
		t.Helper()
		done := make(chan struct{})
		go func() { a.execWG.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the executors did not end by themselves")
		}
	}
	settled() // the boot-resume scan is done: a late one plans a child again
	if err := a.Run(p.ID); err != nil {
		t.Fatal(err)
	}
	settled()
	both := []string{string(PRDPaused), string(PRDPaused)}
	if got := statuses(); !slices.Equal(got, both) {
		t.Fatalf("children = %v, want two paused", got)
	}
	children := m.Store().ListChildPRDs(p.ID)
	for i, want := range []struct {
		parent   PRDStatus
		children []string
	}{
		{PRDBlocked, []string{string(PRDCompleted), string(PRDPaused)}},
		{PRDCompleted, []string{string(PRDCompleted), string(PRDCompleted)}},
	} {
		if _, err := a.Resume(children[i].ID, "operator"); err != nil {
			t.Fatalf("resume child %d: %v", i, err)
		}
		// The child's completion reaches the parent as an event, which no
		// executor count covers: wait for the parent to take the result.
		waitFor(t, "the parent to take the resumed child's result", func() bool {
			s, _ := m.Store().SnapshotPRD(p.ID)
			return slices.ContainsFunc(s.Story[0].Tasks, func(k Task) bool {
				return k.ChildPRDID == children[i].ID && k.Status == TaskCompleted
			})
		})
		settled()
		st, _ := a.prdStatus(p.ID)
		if got := statuses(); st != want.parent || !slices.Equal(got, want.children) {
			t.Fatalf("after resume %d: parent = %s children = %v, want %s %v", i, st, got, want.parent, want.children)
		}
	}
}

// A pause or hold that lands just after the start is saved, before the executor
// reads the status, makes Run refuse. That refusal must not turn the stop into
// approved.
func TestRefusedRunKeepsTheStop(t *testing.T) {
	for _, stop := range []PRDStatus{PRDPaused, PRDHeld} {
		t.Run(string(stop), func(t *testing.T) {
			r := newPauseWalkRig(t, 1, []Task{{Title: "one", Spec: "do one"}}, nil)
			var once sync.Once
			// The hook runs inside the save, under the store lock.
			r.m.Store().SavePRDFailHook = func(p *PRD) bool {
				if p.ID == r.id && p.Status == PRDRunning {
					once.Do(func() { p.Status = stop })
				}
				return false
			}
			if err := r.a.Run(r.id); err != nil {
				t.Fatalf("Run: %v", err)
			}
			r.runUntilExecutorExits(t)
			r.expect(t, "after the refused run", stop)
		})
	}
}

// A pause or cancel that lands between Run's status check and its first write
// of running stands. Pause and cancel do not take m.mu, which Run holds across
// that window; many tasks make the model check inside it take a while, so a
// stop made while the lock stays held lands there. Only the status is asserted:
// when the test misses the window, the stop can follow the first launch.
func TestStopDuringRunStartIsKept(t *testing.T) {
	// The stop must run beside Run: one processor never reaches the window.
	if n := runtime.GOMAXPROCS(0); n < 2 {
		runtime.GOMAXPROCS(2)
		t.Cleanup(func() { runtime.GOMAXPROCS(n) })
	}
	const trials = 40
	tasks := make([]Task, 400)
	for i := range tasks {
		tasks[i] = Task{Title: "t", Spec: "do it"}
	}
	for _, act := range []PRDStatus{PRDPaused, PRDCancelled} {
		t.Run(string(act), func(t *testing.T) {
			lost, inWindow := 0, 0
			for i := 0; i < trials; i++ {
				m, err := NewManager(t.TempDir(), DefaultConfig(), fakeDecompose)
				if err != nil {
					t.Fatal(err)
				}
				p, err := m.CreatePRD("spec", t.TempDir(), "", "", "")
				if err != nil {
					t.Fatal(err)
				}
				if err := m.Store().SetStories(p.ID, []Story{{Title: "S", Tasks: slices.Clone(tasks)}}); err != nil {
					t.Fatal(err)
				}
				cur, _ := m.Store().GetPRD(p.ID)
				cur.Status = PRDRunning
				if err := m.Store().SavePRD(cur); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan struct{})
				go func() {
					defer close(done)
					_ = m.Run(ctx, p.ID, func(context.Context, SpawnRequest) (SpawnResult, error) {
						cancel() // ends the walk: the status is the proof
						return SpawnResult{SessionID: "s"}, nil
					}, fakeVerify)
				}()
				held := waitMutexHeld(&m.mu, 100*time.Microsecond, done)
				if held {
					inWindow++
				}
				if act == PRDPaused {
					if _, err := m.Pause(p.ID, "operator"); err != nil {
						t.Fatalf("Pause: %v", err)
					}
				} else {
					cancel()
					m.Store().WithLock(func() { cur.Status = PRDCancelled })
					if err := m.Store().SavePRD(cur); err != nil {
						t.Fatal(err)
					}
				}
				<-done
				cancel()
				s, _ := m.Store().SnapshotPRD(p.ID)
				if s.Status != act {
					lost++
				}
			}
			if lost != 0 {
				t.Errorf("%s written over in %d of %d runs", act, lost, trials)
			}
			if inWindow == 0 {
				t.Errorf("no run of %d reached the start window", trials)
			}
		})
	}
}

// waitMutexHeld returns true once mu has stayed locked for atLeast, or false
// when done closes first.
func waitMutexHeld(mu *sync.Mutex, atLeast time.Duration, done <-chan struct{}) bool {
	for {
		select {
		case <-done:
			return false
		default:
		}
		start, held := time.Now(), true
		for held && time.Since(start) < atLeast {
			if mu.TryLock() {
				mu.Unlock()
				held = false
			}
		}
		if held {
			return true
		}
		runtime.Gosched()
	}
}
