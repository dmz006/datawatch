package main

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/sessionfacts"
)

type setterRow struct {
	name, id, output     string
	record               session.Session
	logAt, channelAt     time.Duration
	noUpdate             bool
	alive, read, started bool
	state                string
	lost                 string // "", "done", "cut off" or "terminal"
	life                 time.Duration
}

// setterRows covers every answer the engine's read setters can give; times are offsets from one base.
func setterRows() []setterRow {
	claude := func(state session.State, tmux string) session.Session {
		return session.Session{State: state, BackendFamily: "claude-code", TmuxSession: tmux}
	}
	ready := claude(session.StateWaitingInput, "cs-aa02")
	ready.ChannelReady = true
	refused := claude(session.StateFailed, "")
	refused.LaunchFailure = "the model was refused"
	cut := claude(session.StateFailed, "cs-aa05")
	cut.LostInRestart = true
	finished := claude(session.StateFailed, "cs-aa06")
	finished.LostInRestart = true
	gone := claude(session.StateFailed, "cs-aa07")
	gone.TerminalLost = true
	return []setterRow{
		{name: "running", id: "aa01", output: "working\n", record: claude(session.StateRunning, "cs-aa01"),
			alive: true, read: true, state: "running", life: time.Minute},
		{name: "channel ready and waiting", id: "aa02", output: "ready\n", record: ready, channelAt: 10 * time.Minute,
			alive: true, read: true, started: true, state: "waiting_input", life: 10 * time.Minute},
		// The start limit is claude-code's alone, so another backend reports no state.
		{name: "rate limited pi", id: "aa03", output: "waiting\n", logAt: 20 * time.Minute,
			record: session.Session{State: session.StateRateLimited, BackendFamily: "pi", TmuxSession: "cs-aa03"},
			alive:  true, read: true, started: true, life: 20 * time.Minute},
		{name: "failed launch", id: "aa04", output: "no such model\n", record: refused, state: "failed", life: time.Minute},
		{name: "cut off by a restart", id: "aa05", output: "half way\n", record: cut,
			read: true, state: "failed", lost: "cut off", life: time.Minute},
		{name: "finished before a restart", id: "aa06", output: "DATAWATCH_COMPLETE: all done\n", record: finished,
			read: true, state: "failed", lost: "done", life: time.Minute},
		{name: "terminal gone", id: "aa07", output: "half way\n", record: gone,
			read: true, state: "failed", lost: "terminal", life: time.Minute},
		{name: "complete", id: "aa08", output: "done\n", record: claude(session.StateComplete, ""),
			read: true, state: "complete", life: time.Minute},
		{name: "killed", id: "aa09", output: "stopped\n", record: claude(session.StateKilled, ""),
			read: true, state: "killed", life: time.Minute},
		{name: "never updated", id: "aa10", output: "x\n", record: claude(session.StateRunning, ""), noUpdate: true,
			alive: true, read: true, state: "running"},
	}
}

func setterSessions(t *testing.T) (*daemonSessions, map[string]*session.Session, time.Time) {
	t.Helper()
	mgr, fake := adapterManager(t)
	fake.PaneCmd = map[string]string{"cs-aa03": "pi"}
	base := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	records := map[string]*session.Session{}
	for _, row := range setterRows() {
		s := adapterRecord(t, mgr, row.id, row.output, row.record)
		s.UpdatedAt = base.Add(time.Minute)
		if row.noUpdate {
			s.UpdatedAt = time.Time{}
		}
		if row.channelAt != 0 {
			s.LastChannelEventAt = base.Add(row.channelAt)
		}
		if err := os.Chtimes(s.LogFile, base.Add(row.logAt), base.Add(row.logAt)); err != nil {
			t.Fatal(err)
		}
		if err := mgr.SaveSession(s); err != nil {
			t.Fatal(err)
		}
		records[row.id] = s
	}
	return &daemonSessions{mgr: mgr, cfg: config.DefaultConfig()}, records, base
}

func lostKind(done bool, err error) string {
	var cut *autonomouspkg.RestartCutOff
	switch {
	case done && err == nil:
		return "done"
	case errors.As(err, &cut):
		return "cut off"
	case err != nil:
		return "terminal"
	}
	return ""
}

func typedInto(fake *session.FakeTmux, tmux, text string) bool {
	for _, c := range fake.CallsSnapshot() {
		if c.Session == tmux && strings.Contains(strings.Join(c.Args, " "), text) {
			return true
		}
	}
	return false
}

// Design piece 66, second read change 11: each setter answers from the adapter what its closure answered.
func TestSetterAnswersAreUnchanged(t *testing.T) {
	t.Run("reads", func(t *testing.T) {
		a, records, base := setterSessions(t)
		for _, row := range setterRows() {
			s := records[row.id]
			for _, id := range []string{s.FullID, s.ID} {
				if got := a.alive(id); got != row.alive {
					t.Errorf("%s: alive = %v", row.name, got)
				}
				if got := lostKind(a.lost(id)); got != row.lost {
					t.Errorf("%s: lost = %q, want %q", row.name, got, row.lost)
				}
				at, ok := a.lastOutput(id)
				if ok == row.noUpdate || ok && !at.Equal(base.Add(time.Minute)) || !ok && !at.IsZero() {
					t.Errorf("%s: last output = %v, %v", row.name, at, ok)
				}
				out, read := a.output(id)
				if read != row.read || read && !strings.Contains(out, strings.TrimSpace(row.output)) || !read && out != "" {
					t.Errorf("%s: output = %q, %v", row.name, out, read)
				}
				if got := a.agentStarted(id); got != row.started {
					t.Errorf("%s: agent started = %v", row.name, got)
				}
				if got := a.adoptedState(id); got != row.state {
					t.Errorf("%s: state = %q, want %q", row.name, got, row.state)
				}
				if got := a.lastLife(id); !got.Equal(base.Add(row.life)) {
					t.Errorf("%s: last life = %v, want %v", row.name, got, base.Add(row.life))
				}
			}
		}
		const none = "testhost-none"
		if a.alive(none) || a.agentStarted(none) || a.adoptedState(none) != "" || !a.lastLife(none).IsZero() {
			t.Error("an unknown session answered as a known one")
		}
		if done, err := a.lost(none); done || err != nil {
			t.Errorf("unknown session lost = %v, %v", done, err)
		}
		if at, ok := a.lastOutput(none); ok || !at.IsZero() {
			t.Errorf("unknown session last output = %v, %v", at, ok)
		}
		if out, ok := a.output(none); ok || out != "" {
			t.Errorf("unknown session output = %q, %v", out, ok)
		}
	})

	t.Run("planning sessions", func(t *testing.T) {
		mgr, _ := adapterManager(t)
		a := &daemonSessions{mgr: mgr, cfg: config.DefaultConfig()}
		add := func(id, prd, name string, state session.State) {
			adapterRecord(t, mgr, id, "", session.Session{Name: name, PRDID: prd, State: state})
		}
		const plan = "autonomous:decompose"
		add("dd01", "prd1", plan, session.StateRunning)
		add("dd02", "prd1", plan, session.StateWaitingInput)
		add("dd03", "prd1", plan, session.StateRateLimited)
		add("dd04", "prd1", plan, session.StateComplete)
		add("dd05", "prd1", plan, session.StateFailed)
		add("dd06", "prd1", plan, session.StateKilled)
		add("dd07", "prd1", "autonomous:task:x", session.StateRunning)
		add("dd08", "prd2", plan, session.StateRunning)
		add("dd09", "", plan, session.StateRunning)
		for prd, want := range map[string][]string{
			"prd1": {"testhost-dd01", "testhost-dd02", "testhost-dd03"},
			"prd2": {"testhost-dd08"},
			"":     {"testhost-dd09"},
			"prd3": nil,
		} {
			got := a.decomposeSessions(prd)
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("planning sessions of %q = %v, want %v", prd, got, want)
			}
		}
	})

	t.Run("ends", func(t *testing.T) {
		mgr, _ := adapterManager(t)
		a := &daemonSessions{mgr: mgr, cfg: config.DefaultConfig()}
		live := adapterRecord(t, mgr, "ee01", "", session.Session{State: session.StateRunning})
		if err := a.kill(live.ID, "made-up-caller", "made-up reason"); err != nil {
			t.Fatal(err)
		}
		got, ok := mgr.GetSession(live.FullID)
		if !ok || got.State != session.StateKilled ||
			!strings.Contains(got.EndNote, "made-up-caller") || !strings.Contains(got.EndNote, "made-up reason") {
			t.Errorf("killed record = %+v", got)
		}
		if err := a.kill("testhost-none", "made-up-caller", "made-up reason"); err == nil {
			t.Error("killing an unknown session reported no error")
		}
		a.deleteSession(live.ID)
		if _, ok := mgr.GetSession(live.FullID); ok {
			t.Error("the record was not removed")
		}
		a.deleteSession("testhost-none")
	})

	t.Run("sends", func(t *testing.T) {
		mgr, fake := adapterManager(t)
		a := &daemonSessions{mgr: mgr, cfg: config.DefaultConfig()}
		empty, err := os.ReadFile("../../internal/session/testdata/unsent/claude-nocolor-empty.ansi")
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"ff01", "ff02"} {
			adapterRecord(t, mgr, id, "", session.Session{State: session.StateRunning, BackendFamily: "claude-code", TmuxSession: "cs-" + id})
			fake.Pane["cs-"+id] = string(empty)
		}
		if err := a.continueAfterWait("testhost-ff01"); err != nil {
			t.Fatal(err)
		}
		for _, part := range []string{"[automaton await-external] Your await-external cycle is complete", autonomouspkg.AwaitExternalMarker} {
			if !typedInto(fake, "cs-ff01", part) {
				t.Errorf("the continue line lacks %q", part)
			}
		}
		if err := a.continueLine("testhost-ff02", "made-up decision"); err != nil {
			t.Fatal(err)
		}
		if !typedInto(fake, "cs-ff02", "made-up decision") {
			t.Error("the line was not typed")
		}

		// A box with unsent text: the await-external line is held, the question line is refused.
		for _, send := range []struct {
			name string
			held bool
			call func(*daemonSessions, string) error
		}{
			{"continue", true, func(d *daemonSessions, id string) error { return d.continueAfterWait(id) }},
			{"continue line", false, func(d *daemonSessions, id string) error { return d.continueLine(id, "made-up decision") }},
		} {
			busy, sess := heldTaskManager(t, "claude-code")
			err := send.call(&daemonSessions{mgr: busy, cfg: config.DefaultConfig()}, sess.FullID)
			if err == nil || errors.Is(err, session.ErrInputHeld) != send.held {
				t.Errorf("%s into a busy box: %v", send.name, err)
			}
		}
	})

	t.Run("wiring in the daemon", func(t *testing.T) {
		want := map[string]string{
			"SetSessionKillerFn": "kill", "SetDecomposeSessionsFn": "decomposeSessions", "SetSessionAliveFn": "alive",
			"SetSessionLostFn": "lost", "SetSessionLastOutputFn": "lastOutput", "SetSessionContinueFn": "continueAfterWait",
			"SetSessionContinueLineFn": "continueLine", "SetSessionOutputFn": "output",
			"SetSessionAgentStartedFn": "agentStarted", "SetSessionStateFn": "adoptedState",
			"SetSessionLastLifeFn": "lastLife", "SetSessionDeleteFn": "deleteSession",
		}
		got := map[string]string{}
		handed := false
		ast.Inspect(parsedFile(t, "main.go"), func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			fn, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if arg, ok := call.Args[0].(*ast.Ident); ok && fn.Sel.Name == "SetSessions" {
				handed = arg.Name == "engineSessions"
			}
			if _, moved := want[fn.Sel.Name]; !moved {
				return true
			}
			got[fn.Sel.Name] = "not a method of the adapter"
			if arg, ok := call.Args[0].(*ast.SelectorExpr); ok {
				if on, ok := arg.X.(*ast.Ident); ok && on.Name == "engineSessions" {
					got[fn.Sel.Name] = arg.Sel.Name
				}
			}
			return true
		})
		for setter, method := range want {
			if got[setter] != method {
				t.Errorf("%s is given %q, want %q", setter, got[setter], method)
			}
		}
		if !handed {
			t.Error("the engine is not handed the adapter")
		}
	})
}

func parsedFile(t *testing.T, name string) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), filepath.Clean(name), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// Design piece 66, second read change 11: the facts, End, Send and List are put together from the setters' methods.
func TestFactsUseTheSetterMethods(t *testing.T) {
	a, records, _ := setterSessions(t)
	ctx := context.Background()
	var live []string
	for _, row := range setterRows() {
		s := records[row.id]
		f, err := a.Facts(ctx, sessionfacts.Handle{ID: s.FullID}, sessionfacts.WantStarted)
		if err != nil {
			t.Fatalf("%s: %v", row.name, err)
		}
		out, read := a.output(s.FullID)
		if f.Alive.Alive != a.alive(s.FullID) || !f.LastActivity.At.Equal(a.lastLife(s.FullID)) ||
			f.Output.Text != out || f.Output.Read != read || f.State.AgentStarted.Set != a.agentStarted(s.FullID) {
			t.Errorf("%s: facts differ from the setters: %+v", row.name, f)
		}
		var want error
		if !a.alive(s.FullID) {
			if want = workerLaunchFailure(s); want == nil {
				_, want = a.lost(s.FullID)
			}
		} else {
			live = append(live, s.FullID)
		}
		if f.State.Lost.Set != (want != nil) || want != nil && f.State.Lost.Reason.Error() != want.Error() {
			t.Errorf("%s: lost = %+v, want %v", row.name, f.State.Lost, want)
		}
	}
	listed, err := a.List(ctx, sessionfacts.Filter{LiveOnly: true})
	var ids []string
	for _, h := range listed {
		ids = append(ids, h.ID)
	}
	slices.Sort(ids)
	slices.Sort(live)
	if err != nil || len(live) == 0 || !slices.Equal(ids, live) {
		t.Errorf("live list = %v, %v; the alive setter says %v", ids, err, live)
	}

	calls := map[string][]string{}
	for _, decl := range parsedFile(t, "session_adapter.go").Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if on, ok := sel.X.(*ast.Ident); ok && on.Name == "d" {
					calls[fn.Name.Name] = append(calls[fn.Name.Name], sel.Sel.Name)
				}
			}
			return true
		})
	}
	for user, methods := range map[string][]string{
		"Facts": {"alive", "lastLife", "output", "lost", "agentStarted"},
		"End":   {"kill", "removeRecord"}, "Send": {"typeInto"}, "List": {"alive"},
		"deleteSession": {"removeRecord"}, "continueAfterWait": {"typeInto"}, "continueLine": {"typeInto"},
	} {
		for _, m := range methods {
			if !slices.Contains(calls[user], m) {
				t.Errorf("%s does not use %s", user, m)
			}
		}
	}
	// The other way round would put the setters under the interface's rules.
	for _, setter := range []string{"kill", "removeRecord", "decomposeSessions", "alive", "lost", "lastOutput", "output",
		"agentStarted", "adoptedState", "lastLife", "typeInto", "continueAfterWait", "continueLine"} {
		for _, m := range []string{"Facts", "End", "Send", "List"} {
			if slices.Contains(calls[setter], m) {
				t.Errorf("%s is built from %s", setter, m)
			}
		}
	}
}
