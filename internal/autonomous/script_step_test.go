package autonomous

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/pause"
)

func markerStep(t *testing.T) (dir, marker string, check GateCheck) {
	t.Helper()
	dir = t.TempDir()
	marker = filepath.Join(dir, "started")
	return dir, marker, GateCheck{Kind: GateCheckCommand, Command: "touch started"}
}

func markerExists(t *testing.T, marker string) bool {
	t.Helper()
	_, err := os.Stat(marker)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

type stepOutcome struct {
	res ScriptStepResult
	err error
}

type signallingClock struct{ waiting chan struct{} }

func (signallingClock) Now() time.Time { return time.Now() }

func (c signallingClock) After(time.Duration) <-chan time.Time {
	select {
	case c.waiting <- struct{}{}:
	default:
	}
	return nil
}

// Source: weekly update split plan, "3.1 Can start now": wait on operator pause first
func TestScriptStepStartsNothingWhilePaused(t *testing.T) {
	dir, marker, check := markerStep(t)
	reached, release := make(chan string, 1), make(chan struct{})
	wait := func(_ context.Context, got string) error {
		reached <- got
		<-release
		return nil
	}
	done := make(chan stepOutcome, 1)
	go func() {
		res, err := runScriptStepWith(context.Background(), wait, dir, check, 0)
		done <- stepOutcome{res, err}
	}()

	select {
	case got := <-reached:
		if got != dir {
			t.Fatalf("waited on %q, want %q", got, dir)
		}
	case out := <-done:
		t.Fatalf("the step finished without waiting: %+v", out)
	}
	if markerExists(t, marker) {
		t.Fatal("the command ran while the project was paused")
	}
	close(release)
	out := <-done
	if out.err != nil || out.res.Class != ScriptStepDone {
		t.Fatalf("after the release: %+v", out)
	}
	if !markerExists(t, marker) {
		t.Fatal("the command did not run after the release")
	}
}

// Source: weekly update split plan, "3.1 Can start now": wait on operator pause first
func TestScriptStepStartsNothingWhenThePauseWaitFails(t *testing.T) {
	dir, marker, check := markerStep(t)
	failure := errors.New("wait ended")
	res, err := runScriptStepWith(context.Background(), func(context.Context, string) error { return failure }, dir, check, 0)
	if !errors.Is(err, failure) {
		t.Fatalf("err = %v, want the wait error", err)
	}
	if res != (ScriptStepResult{}) {
		t.Fatalf("a step that never started has no result, got %+v", res)
	}
	if markerExists(t, marker) {
		t.Fatal("the command ran although the pause wait failed")
	}
}

func noWait(context.Context, string) error { return nil }

func setRunRoot(t *testing.T, root string) {
	t.Helper()
	prev := verificationRunRoot()
	SetVerificationRunRoot(root)
	t.Cleanup(func() { SetVerificationRunRoot(prev) })
}

// Source: weekly update split plan, "3.1 Can start now": exit codes 0 done, 1 a model may fix, 2 could not run
func TestScriptStepExitClasses(t *testing.T) {
	command := func(c string) GateCheck { return GateCheck{Kind: GateCheckCommand, Command: c} }
	type exitCase struct {
		name   string
		check  GateCheck
		class  ScriptStepClass
		code   int
		reason string
	}
	shared := []exitCase{
		{"exit 0", command("exit 0"), ScriptStepDone, 0, ""},
		{"exit 1", command("exit 1"), ScriptStepModelMayFix, 1, "code 1"},
		{"exit 2", command("exit 2"), ScriptStepCouldNotRun, 2, "code 2"},
		{"exit 3", command("exit 3"), ScriptStepCouldNotRun, 3, "code 3"},
		{"never started", GateCheck{Kind: GateCheckKind("none")}, ScriptStepCouldNotRun, -1, "unknown gate check kind"},
	}
	for _, mode := range []struct {
		name   string
		root   string
		killed exitCase
	}{
		{"direct", "", exitCase{"killed by a signal", command("kill -9 $$"), ScriptStepCouldNotRun, -1, "signal"}},
		{"durable", filepath.Join(t.TempDir(), "runs"), exitCase{"killed by a signal", command("kill -9 $$"), ScriptStepCouldNotRun, 137, "code 137"}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			setRunRoot(t, mode.root)
			for _, tc := range append([]exitCase{mode.killed}, shared...) {
				t.Run(tc.name, func(t *testing.T) {
					res, err := runScriptStepWith(context.Background(), noWait, t.TempDir(), tc.check, 0)
					if err != nil {
						t.Fatal(err)
					}
					if res.Class != tc.class || res.ExitCode != tc.code || res.Interrupted {
						t.Fatalf("got %+v, want class %q exit %d", res, tc.class, tc.code)
					}
					if tc.reason == "" && res.Reason != "" || !strings.Contains(res.Reason, tc.reason) {
						t.Fatalf("reason %q, want %q", res.Reason, tc.reason)
					}
				})
			}
		})
	}
}

// Source: weekly update split plan, "3.1 Can start now": exit codes 0 done, 1 a model may fix, 2 could not run
func TestScriptStepTimeoutIsCouldNotRun(t *testing.T) {
	res, err := runScriptStepWith(context.Background(), noWait, t.TempDir(),
		GateCheck{Kind: GateCheckCommand, Command: "sleep 60"}, 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if res.Class != ScriptStepCouldNotRun || res.ExitCode != -1 || !strings.Contains(res.Reason, "timed out") {
		t.Fatalf("got %+v", res)
	}
}

// Source: weekly update split plan, "3.1 Can start now": return exit class and report
func TestScriptStepReportIsTheOutput(t *testing.T) {
	res, err := runScriptStepWith(context.Background(), noWait, t.TempDir(),
		GateCheck{Kind: GateCheckCommand, Command: "echo found-one; echo found-two >&2; exit 1"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Report != "found-one\nfound-two\n" {
		t.Fatalf("report %q", res.Report)
	}
}

// Source: weekly update split plan, "3.1 Can start now": exit codes 0 done, 1 a model may fix, 2 could not run
func TestScriptStepInterruptedRunIsCouldNotRun(t *testing.T) {
	setRunRoot(t, filepath.Join(t.TempDir(), "runs"))

	dir := t.TempDir()
	started, release := filepath.Join(dir, "started"), filepath.Join(dir, "release")
	for _, p := range []string{started, release} {
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := GateCheck{Kind: GateCheckCommand, Command: "echo up > started; read go < release; exit 0"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan stepOutcome, 1)
	go func() {
		res, err := runScriptStepWith(ctx, noWait, dir, check, time.Minute)
		done <- stepOutcome{res, err}
	}()
	if _, err := os.ReadFile(started); err != nil {
		t.Fatal(err)
	}
	cancel()
	out := <-done
	if err := os.WriteFile(release, []byte("go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out.err != nil || out.res.Class != ScriptStepCouldNotRun || !out.res.Interrupted {
		t.Fatalf("an interrupted run: %+v", out)
	}
	res, err := runScriptStepWith(context.Background(), noWait, dir, check, time.Minute)
	if err != nil || res.Class != ScriptStepDone || res.Interrupted {
		t.Fatalf("the re-attached run: %+v, %v", res, err)
	}
}

func taskStatuses(t *testing.T, m *Manager, id string) string {
	t.Helper()
	prd, ok := m.Store().GetPRD(id)
	if !ok {
		t.Fatalf("automaton %q is gone", id)
	}
	out := fmt.Sprintf("%s=%s", prd.ID, prd.Status)
	for _, s := range prd.Story {
		out += fmt.Sprintf(" %s=%s", s.ID, s.Status)
		for _, task := range s.Tasks {
			out += fmt.Sprintf(" %s=%s", task.ID, task.Status)
		}
	}
	return out
}

// Source: weekly update split plan, "3.1 Can start now": Writes no task status.
func TestScriptStepWritesNoTaskStatus(t *testing.T) {
	m, prd := bl386Setup(t)
	before := taskStatuses(t, m, prd.ID)
	if len(prd.Story) == 0 || len(prd.Story[0].Tasks) == 0 {
		t.Fatal("setup: the Automaton has no task")
	}
	dir := t.TempDir()
	for _, command := range []string{"exit 0", "exit 1", "exit 2"} {
		if _, err := m.runScriptStep(context.Background(), dir, GateCheck{Kind: GateCheckCommand, Command: command}, 0); err != nil {
			t.Fatal(err)
		}
	}
	if after := taskStatuses(t, m, prd.ID); after != before {
		t.Fatalf("statuses changed: before %q, after %q", before, after)
	}
}

// Source: weekly update split plan, "3.1 Can start now": wait on operator pause first
func TestScriptStepWaitsOnTheRealPause(t *testing.T) {
	m, _ := bl386Setup(t)
	dir, marker, check := markerStep(t)
	ps := newPauseStore(t)
	m.SetPauseGate(ps)
	if _, err := ps.Pause(pause.ScopeProject, dir, "release freeze", "operator"); err != nil {
		t.Fatal(err)
	}
	clock := signallingClock{waiting: make(chan struct{}, 1)}
	m.SetWaitClock(clock)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan stepOutcome, 1)
	go func() {
		res, err := m.runScriptStep(ctx, dir, check, 0)
		done <- stepOutcome{res, err}
	}()

	select {
	case <-clock.waiting:
	case out := <-done:
		t.Fatalf("the step did not wait on the pause: %+v", out)
	}
	cancel()
	out := <-done
	if !errors.Is(out.err, context.Canceled) {
		t.Fatalf("err = %v, want the context error", out.err)
	}
	if markerExists(t, marker) {
		t.Fatal("the command ran in a paused project")
	}
}
