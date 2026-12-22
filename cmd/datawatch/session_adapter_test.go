package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/capacity"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/server"
	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/sessionfacts"
	"github.com/dmz006/datawatch/internal/spendledger"
	"github.com/dmz006/datawatch/internal/workarea"
	"github.com/dmz006/datawatch/internal/workerprofile"
)

func adapterManager(t *testing.T) (*session.Manager, *session.FakeTmux) {
	t.Helper()
	mgr, err := session.NewManager("testhost", t.TempDir(), "/bin/echo", 0)
	if err != nil {
		t.Fatal(err)
	}
	trackSessionManager(t, mgr)
	return mgr, mgr.WithFakeTmux()
}

func adapterRecord(t *testing.T, mgr *session.Manager, id, output string, s session.Session) *session.Session {
	t.Helper()
	s.ID, s.FullID, s.Hostname = id, "testhost-"+id, "testhost"
	s.LogFile = filepath.Join(t.TempDir(), "output.log")
	if err := os.WriteFile(s.LogFile, []byte(output), 0o600); err != nil {
		t.Fatal(err)
	}
	if s.CreatedAt.IsZero() {
		s.CreatedAt = time.Now().Add(-time.Hour)
	}
	s.UpdatedAt = time.Now().Add(-time.Minute)
	if err := mgr.SaveSession(&s); err != nil {
		t.Fatal(err)
	}
	return &s
}

// Design piece 66: each of the six facts comes from the read the daemon makes today.
func TestAdapterFactsComeFromTodaysReads(t *testing.T) {
	mgr, fake := adapterManager(t)
	a := &daemonSessions{mgr: mgr, cfg: config.DefaultConfig()}
	ctx := context.Background()

	rows := []struct {
		name, id, output       string
		record                 session.Session
		signal                 bool
		alive, line, lost, out bool
	}{
		{name: "running", id: "aa01", output: "working\n", alive: true, out: true,
			record: session.Session{State: session.StateRunning, BackendFamily: "claude-code", TmuxSession: "cs-aa01"}},
		{name: "waiting with a completion line", id: "aa02", output: "DATAWATCH_COMPLETE: all done\n",
			signal: true, alive: true, line: true, out: true,
			record: session.Session{State: session.StateWaitingInput, BackendFamily: "claude-code", TmuxSession: "cs-aa02", OneShot: true}},
		{name: "failed launch", id: "aa03", output: "no such model\n", lost: true,
			record: session.Session{State: session.StateFailed, BackendFamily: "claude-code", LaunchFailure: "the model was refused"}},
		{name: "lost in a restart", id: "aa04", output: "half way\n", lost: true, out: true,
			record: session.Session{State: session.StateFailed, BackendFamily: "claude-code", TmuxSession: "cs-aa04", LostInRestart: true}},
		{name: "killed", id: "aa05", output: "stopped\n", out: true,
			record: session.Session{State: session.StateKilled, BackendFamily: "claude-code", TmuxSession: "cs-aa05"}},
	}
	for _, row := range rows {
		s := adapterRecord(t, mgr, row.id, row.output, row.record)
		if row.signal {
			path := mgr.FinishSignalPath(s)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("done"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for _, id := range []string{s.FullID, s.ID} {
			f, err := a.Facts(ctx, sessionfacts.Handle{ID: id})
			if err != nil {
				t.Fatalf("%s: %v", row.name, err)
			}
			if f.Alive != (sessionfacts.AliveFact{Alive: row.alive, Source: sessionfacts.SourceRecord}) {
				t.Errorf("%s: alive = %+v", row.name, f.Alive)
			}
			if want := autonomouspkg.SessionLastLifeAt(s); !f.LastActivity.At.Equal(want) || f.LastActivity.Source != sessionfacts.SourceRecord {
				t.Errorf("%s: last activity = %+v, want %v", row.name, f.LastActivity, want)
			}
			wantOut, ok := recordedOutput(mgr, s.FullID)
			if ok != row.out || f.Output != (sessionfacts.OutputFact{Read: ok, Text: wantOut, Source: sessionfacts.SourceRecord}) {
				t.Errorf("%s: output = %+v", row.name, f.Output)
			}
			if f.State.Word != string(s.State) || !f.State.Since.Equal(s.UpdatedAt) {
				t.Errorf("%s: state %q since %v", row.name, f.State.Word, f.State.Since)
			}
			if f.State.Source != sessionfacts.SourceRecord {
				t.Errorf("%s: state source = %q, want %q", row.name, f.State.Source, sessionfacts.SourceRecord)
			}
			if f.State.FinishSignalled != (sessionfacts.Mark{Set: row.signal, Source: sessionfacts.SourceFinishSignal}) {
				t.Errorf("%s: finish signalled = %+v", row.name, f.State.FinishSignalled)
			}
			if f.State.CompletionLine != (sessionfacts.Mark{Set: row.line, Source: sessionfacts.SourceScreenBackup}) {
				t.Errorf("%s: completion line = %+v", row.name, f.State.CompletionLine)
			}
			if f.State.Lost.Set != row.lost || (f.State.Lost.Reason != nil) != row.lost {
				t.Errorf("%s: lost = %+v", row.name, f.State.Lost)
			}
			if f.State.AgentStarted.Read || f.Busy.Read || f.WorkChanged.Read {
				t.Errorf("%s: a fact nobody asked for was read: %+v", row.name, f)
			}
		}
	}

	f, err := a.Facts(ctx, sessionfacts.Handle{ID: "testhost-aa03"})
	if err != nil || f.State.Lost.Reason == nil || !strings.Contains(f.State.Lost.Reason.Error(), "the model was refused") {
		t.Errorf("failed launch reason = %v, %v", f.State.Lost.Reason, err)
	}
	f, err = a.Facts(ctx, sessionfacts.Handle{ID: "testhost-aa04"})
	var cut *autonomouspkg.RestartCutOff
	if err != nil || !errors.As(f.State.Lost.Reason, &cut) {
		t.Errorf("lost in a restart reason = %v, %v", f.State.Lost.Reason, err)
	}

	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	pi := adapterRecord(t, mgr, "bb01", "", session.Session{State: session.StateRunning, BackendFamily: "pi", ChannelReady: true, ProjectDir: work})
	f, err = a.Facts(ctx, sessionfacts.Handle{ID: pi.FullID}, sessionfacts.WantStarted, sessionfacts.WantBusy, sessionfacts.WantWorkChanged)
	if err != nil {
		t.Fatal(err)
	}
	if !f.State.AgentStarted.Read || f.State.AgentStarted.Set != mgr.AgentStarted(pi.FullID) || !f.State.AgentStarted.Set {
		t.Errorf("agent started = %+v", f.State.AgentStarted)
	}
	if f.Busy != (sessionfacts.BusyFact{Read: true, Busy: true, Source: sessionfacts.SourceChannel}) {
		t.Errorf("busy of a running pi session = %+v", f.Busy)
	}
	fingerprint, head := workDirFingerprint(work)
	if fingerprint == "" || f.WorkChanged != (sessionfacts.WorkChangedFact{Read: true, Fingerprint: fingerprint, Head: head, Source: sessionfacts.SourceRecord}) {
		t.Errorf("work changed = %+v, want %q %q", f.WorkChanged, fingerprint, head)
	}

	// The pi case above answers yes to both facts, so a hard-coded yes would pass without this one.
	cc := adapterRecord(t, mgr, "bb02", "", session.Session{State: session.StateRunning, BackendFamily: "claude-code", TmuxSession: "cs-bb02"})
	f, err = a.Facts(ctx, sessionfacts.Handle{ID: cc.FullID}, sessionfacts.WantStarted, sessionfacts.WantWorkChanged)
	if err != nil {
		t.Fatal(err)
	}
	if !f.State.AgentStarted.Read || f.State.AgentStarted.Set || f.State.AgentStarted.Source != sessionfacts.SourceScreenBackup {
		t.Errorf("agent of a not-started claude-code session = %+v", f.State.AgentStarted)
	}
	if f.WorkChanged.Read {
		t.Errorf("work changed with no folder = %+v", f.WorkChanged)
	}

	// A failed capture ends the probe before it looks for a process, so no terminal command runs here.
	fake.FailNextOp = map[string]int{"capture-live-tail": 1}
	before := fake.Count("capture-live-tail")
	f, err = a.Facts(ctx, sessionfacts.Handle{ID: "testhost-aa01"}, sessionfacts.WantBusy)
	if err != nil || fake.Count("capture-live-tail") != before+1 ||
		f.Busy != (sessionfacts.BusyFact{Read: true, Source: sessionfacts.SourceScreenBackup}) {
		t.Errorf("claude-code busy = %+v, %v", f.Busy, err)
	}

	if _, err := a.Facts(ctx, sessionfacts.Handle{ID: "testhost-none"}); !errors.Is(err, errSessionNotFound) {
		t.Errorf("unknown id: %v", err)
	}
}

type recordedStart struct {
	method, path string
	header       http.Header
	body         []byte
}

func startRoute(t *testing.T, status int, answer string) (*config.Config, *[]recordedStart) {
	t.Helper()
	got := &[]recordedStart{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*got = append(*got, recordedStart{r.Method, r.URL.Path, r.Header.Clone(), body})
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	host, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.Server.Host = host
	if cfg.Server.Port, err = strconv.Atoi(port); err != nil {
		t.Fatal(err)
	}
	cfg.Server.Token = "made-up-token"
	return cfg, got
}

func startPair(t *testing.T, full bool) (autonomouspkg.SpawnRequest, sessionfacts.StartRequest) {
	t.Helper()
	old := autonomouspkg.SpawnRequest{PRDID: "prd1", StoryID: "s1", TaskID: "t1", Backend: "claude-code",
		ProjectDir: "/work/one", Effort: autonomouspkg.EffortHigh}
	req := sessionfacts.StartRequest{
		Area: workarea.Area{Place: workarea.Place{Machine: workarea.MachineLocal, Path: "/work/one"}},
		Task: "do the thing", Role: spendledger.RoleWorker, OneShot: true,
		Work:     sessionfacts.Work{AutomatonID: "prd1", StoryID: "s1", TaskID: "t1"},
		Resource: sessionfacts.Resource{Backend: "claude-code", Effort: "thorough", ClaudeEffort: "high"},
		Env:      sessionfacts.Env{ScrubTmux: true},
		Name:     autonomousTaskSessionName(""),
	}
	if !full {
		return old, req
	}
	old.Title, old.Model, old.ThinkingLevel = "Add it", "opus", "low"
	old.PermissionMode, old.LSPLanguage, old.ProjectProfile = "plan", "go", "web"
	old.WriteScope, old.ComputeNode = []string{"internal/"}, "node1"
	old.Git, old.SkipDirtyCapture = true, true
	old.WorkerProfile, old.WorkerProfileApplied = workerprofile.WorkerProfile{Name: "minimal", Context: "minimal"}, true
	profile, err := json.Marshal(old.WorkerProfile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(profile)
	req.Name, req.TaskTitle = autonomousTaskSessionName("Add it"), "Add it"
	req.Resource.Model, req.Resource.ThinkingLevel = "opus", "low"
	req.Resource.PermissionMode, req.Resource.LSPLanguage, req.Resource.ProjectProfile = "plan", "go", "web"
	req.Resource.Node, req.Resource.NodeAdvisory, req.Resource.WorkerProfile = "node1", true, json.RawMessage(text)
	req.WriteScope, req.Git, req.RequireExistingWorktree = []string{"internal/"}, true, true
	return old, req
}

func mapStartBody(t *testing.T, body []byte) map[string]json.RawMessage {
	t.Helper()
	posted := map[string]json.RawMessage{}
	if err := json.Unmarshal(body, &posted); err != nil {
		t.Fatalf("posted body is not a JSON object: %v\n%s", err, body)
	}
	return posted
}

// Design piece 66: a start still goes through the daemon's own start route, with today's body.
func TestAdapterStartPostsToTheStartRoute(t *testing.T) {
	cfg, got := startRoute(t, http.StatusOK,
		`{"id":"ab12","full_id":"testhost-ab12","hostname":"testhost","compute_node_ref":"node2","profile_fallback_reason":"no such profile","spend_role":"worker","prd_id":"prd1"}`)
	mgr, _ := adapterManager(t)
	a := &daemonSessions{mgr: mgr, cfg: cfg}

	for i, full := range []bool{true, false} {
		old, req := startPair(t, full)
		h, err := a.Start(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		want := sessionfacts.Handle{ID: "testhost-ab12", ShortID: "ab12", Machine: "testhost", Role: "worker",
			Work: sessionfacts.Work{AutomatonID: "prd1"}, Node: "node2", ProfileFallbackReason: "no such profile"}
		if h != want {
			t.Errorf("handle = %+v, want %+v", h, want)
		}
		sent := (*got)[i]
		if sent.method != http.MethodPost || sent.path != "/api/sessions/start" {
			t.Errorf("sent %s %s", sent.method, sent.path)
		}
		for name, value := range map[string]string{
			"Content-Type":                "application/json",
			server.InternalLaunchHeader:   server.InternalLaunchValue(capacity.ClassWorker),
			server.InternalModelUseHeader: string(inference.UseTask),
			"Authorization":               "Bearer made-up-token",
		} {
			if sent.header.Get(name) != value {
				t.Errorf("header %s differs", name)
			}
		}
		body, err := json.Marshal(buildAutonomousSessionBody(old, "do the thing", cfg.Session.LLMBackend))
		if err != nil {
			t.Fatal(err)
		}
		if string(sent.body) != string(body) {
			t.Errorf("full=%v: posted\n%s\nwant\n%s", full, sent.body, body)
		}
	}

	// Design piece 66: the effort fields are claude-code-only, so a non-claude start must drop both.
	cfgNC, gotNC := startRoute(t, http.StatusOK, `{"id":"nc01","full_id":"testhost-nc01","hostname":"testhost","prd_id":"prd1"}`)
	aNC := &daemonSessions{mgr: mgr, cfg: cfgNC}
	_, reqNC := startPair(t, true)
	reqNC.Resource.Backend = "pi"
	if _, err := aNC.Start(context.Background(), reqNC); err != nil {
		t.Fatal(err)
	}
	posted := mapStartBody(t, (*gotNC)[0].body)
	if _, ok := posted["claude_effort"]; ok {
		t.Errorf("non-claude start posts claude_effort: %s", (*gotNC)[0].body)
	}
	if _, ok := posted["worker_profile"]; ok {
		t.Errorf("non-claude start posts worker_profile: %s", (*gotNC)[0].body)
	}
	// Design piece 66: an empty effort level must not post a claude_effort key.
	cfgCE, gotCE := startRoute(t, http.StatusOK, `{"id":"ce01","full_id":"testhost-ce01","hostname":"testhost","prd_id":"prd1"}`)
	aCE := &daemonSessions{mgr: mgr, cfg: cfgCE}
	_, reqCE := startPair(t, true)
	reqCE.Resource.ClaudeEffort = ""
	if _, err := aCE.Start(context.Background(), reqCE); err != nil {
		t.Fatal(err)
	}
	posted = mapStartBody(t, (*gotCE)[0].body)
	if _, ok := posted["claude_effort"]; ok {
		t.Errorf("claude start with no effort posts claude_effort: %s", (*gotCE)[0].body)
	}

	refused, _ := startRoute(t, http.StatusTooManyRequests, "no free slot")
	a.cfg = refused
	_, req := startPair(t, false)
	if _, err := a.Start(context.Background(), req); err == nil || err.Error() != "session start: 429 Too Many Requests — no free slot" {
		t.Errorf("refused start: %v", err)
	}
}

// Design piece 66: only the worker start is built; the judge and planner starts are later work.
func TestAdapterRefusesAStartForAnotherRole(t *testing.T) {
	cfg, got := startRoute(t, http.StatusOK, `{"id":"ab12"}`)
	mgr, _ := adapterManager(t)
	a := &daemonSessions{mgr: mgr, cfg: cfg}
	for _, role := range []string{spendledger.RoleDecompose, spendledger.RoleVerification, ""} {
		_, req := startPair(t, false)
		req.Role = role
		if _, err := a.Start(context.Background(), req); err == nil || !strings.Contains(err.Error(), strconv.Quote(role)) {
			t.Errorf("role %q: %v", role, err)
		}
	}
	if len(*got) != 0 {
		t.Errorf("%d refused starts were posted", len(*got))
	}
}

// Design piece 66: End, Send and List do what the engine's setters do today.
func TestAdapterEndSendList(t *testing.T) {
	mgr, fake := adapterManager(t)
	a := &daemonSessions{mgr: mgr, cfg: config.DefaultConfig()}
	ctx := context.Background()
	plan := session.Session{Name: "autonomous:decompose", PRDID: "prd1", TmuxSession: "cs-cc01", BackendFamily: "claude-code", State: session.StateRunning}
	live := adapterRecord(t, mgr, "cc01", "", plan)
	plan.State, plan.TmuxSession = session.StateComplete, "cs-cc02"
	adapterRecord(t, mgr, "cc02", "", plan)
	adapterRecord(t, mgr, "cc03", "", session.Session{Name: "autonomous:task:x", PRDID: "prd2", TaskID: "t9", StoryID: "s9",
		SpendRole: "worker", BackendFamily: "pi", State: session.StateRunning})
	other := adapterRecord(t, mgr, "cc04", "", session.Session{Name: "autonomous:task:y", PRDID: "prd1", TmuxSession: "cs-cc04",
		BackendFamily: "claude-code", State: session.StateRunning})

	got, err := a.List(ctx, sessionfacts.Filter{AutomatonID: "prd1", Name: "autonomous:decompose", LiveOnly: true})
	if err != nil || len(got) != 1 || got[0].ID != live.FullID {
		t.Errorf("live planning sessions = %+v, %v", got, err)
	}
	// Design piece 66: the decompose filter matches by name, so a different prd1 session stays out.
	for _, h := range got {
		if h.ID == other.FullID {
			t.Errorf("decompose filter returned a non-decompose prd1 session: %+v", h)
		}
	}
	got, err = a.List(ctx, sessionfacts.Filter{AutomatonID: "prd2"})
	want := sessionfacts.Handle{ID: "testhost-cc03", ShortID: "cc03", Machine: "testhost", BackendFamily: "pi", Role: "worker",
		Work: sessionfacts.Work{AutomatonID: "prd2", StoryID: "s9", TaskID: "t9"}}
	if err == nil && len(got) == 1 {
		want.StartedAt = got[0].StartedAt
	}
	if err != nil || len(got) != 1 || got[0] != want || got[0].StartedAt.IsZero() {
		t.Errorf("handle from the record = %+v, %v", got, err)
	}
	if all, err := a.List(ctx, sessionfacts.Filter{}); err != nil || len(all) != 4 {
		t.Errorf("unfiltered list = %d, %v", len(all), err)
	}

	empty, err := os.ReadFile("../../internal/session/testdata/unsent/claude-nocolor-empty.ansi")
	if err != nil {
		t.Fatal(err)
	}
	fake.Pane[live.TmuxSession] = string(empty)
	if err := a.Send(ctx, sessionfacts.Handle{ID: live.FullID}, sessionfacts.Input{Text: "carry on", Source: "automaton"}); err != nil {
		t.Fatal(err)
	}
	typed := false
	for _, c := range fake.CallsSnapshot() {
		typed = typed || c.Session == live.TmuxSession && strings.Contains(strings.Join(c.Args, " "), "carry on")
	}
	if !typed {
		t.Error("the input was not typed into the session")
	}
	busy, sess := heldTaskManager(t, "claude-code")
	held := &daemonSessions{mgr: busy, cfg: config.DefaultConfig()}
	err = held.Send(ctx, sessionfacts.Handle{ID: sess.FullID},
		sessionfacts.Input{Text: sess.Task, Source: "channel-task", HoldWhileBusy: true})
	if !errors.Is(err, session.ErrInputHeld) {
		t.Errorf("input to a busy box with the hold mark: %v", err)
	}

	end := sessionfacts.EndNote{Caller: "made-up-caller", Reason: "made-up reason"}
	if err := a.End(ctx, sessionfacts.Handle{ID: live.ID}, end); err != nil {
		t.Fatal(err)
	}
	ended, ok := mgr.GetSession(live.FullID)
	if !ok || ended.State != session.StateKilled || !strings.Contains(ended.EndNote, "made-up reason") {
		t.Errorf("ended record = %+v", ended)
	}
	end.RemoveRecord = true
	if err := a.End(ctx, sessionfacts.Handle{ID: live.ID}, end); err != nil {
		t.Fatal(err)
	}
	if _, ok := mgr.GetSession(live.FullID); ok {
		t.Error("the record was not removed")
	}
	if err := a.End(ctx, sessionfacts.Handle{ID: "testhost-none"}, end); err != nil {
		t.Errorf("removing an unknown session: %v", err)
	}
}
