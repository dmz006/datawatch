package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/workerprofile"
)

type workerStartCase struct {
	name           string
	req            autonomouspkg.SpawnRequest
	spec           string
	defaultBackend string
}

// workerStartCases is the table behind testdata/worker_start_bodies.json.
func workerStartCases() []workerStartCase {
	everything := autonomouspkg.SpawnRequest{
		TaskID: "t1", StoryID: "s1", PRDID: "prd1", Title: "Add <it> & test",
		Spec: "do <the> thing & report", ProjectDir: "/work/one", Backend: "claude-code",
		Effort: autonomouspkg.EffortMax, Model: "opus", ThinkingLevel: "low", PermissionMode: "plan",
		RetryHint: "try again", ProjectProfile: "web", Branch: "automaton/prd1", PushOnComplete: "true",
		WorkerProfile: workerprofile.WorkerProfile{
			Name:    "mine",
			MCP:     workerprofile.MCPSelection{Mode: workerprofile.MCPNone},
			Tools:   workerprofile.ToolSelection{Mode: workerprofile.ToolsAllow, Allow: []string{"Read", "Edit"}},
			Skills:  true,
			Context: workerprofile.ContextMinimal, Model: "a<b>&c", Effort: "high",
		},
		WorkerProfileApplied: true, Git: true, ContextPrepend: "plugin context", LSPLanguage: "go",
		SkipDirtyCapture: true, WriteScope: []string{"internal/", "cmd/"}, AttemptRefs: []string{"refs/x"},
		CleanRestart: true, ComputeNode: "node1",
	}
	with := func(change func(*autonomouspkg.SpawnRequest)) autonomouspkg.SpawnRequest {
		r := everything
		change(&r)
		return r
	}
	return []workerStartCase{
		{name: "nothing set"},
		{name: "everything on claude-code", req: everything, spec: everything.Spec},
		{name: "everything on another backend", spec: everything.Spec,
			req: with(func(r *autonomouspkg.SpawnRequest) { r.Backend, r.Effort = "opencode", autonomouspkg.EffortHigh })},
		{name: "no backend, default is claude-code", spec: everything.Spec, defaultBackend: "claude-code",
			req: with(func(r *autonomouspkg.SpawnRequest) { r.Backend, r.Effort = "", autonomouspkg.EffortLow })},
		{name: "no backend, default is another", spec: everything.Spec, defaultBackend: "opencode",
			req: with(func(r *autonomouspkg.SpawnRequest) { r.Backend, r.Effort = "", autonomouspkg.EffortMedium })},
		{name: "effort only claude knows", spec: everything.Spec,
			req: with(func(r *autonomouspkg.SpawnRequest) { r.Effort = "xhigh" })},
		{name: "unknown effort", spec: everything.Spec,
			req: with(func(r *autonomouspkg.SpawnRequest) { r.Effort = "bogus" })},
		{name: "empty profile applied", req: autonomouspkg.SpawnRequest{WorkerProfileApplied: true}},
		{name: "profile named and not applied", spec: everything.Spec,
			req: with(func(r *autonomouspkg.SpawnRequest) { r.WorkerProfileApplied = false })},
		{name: "task and story only", req: autonomouspkg.SpawnRequest{TaskID: "t2", StoryID: "s2"}},
	}
}

// Design piece 66: moving the worker start onto Start posts the bytes recorded before the move.
func TestWorkerStartPostsTheSameBytes(t *testing.T) {
	raw, err := os.ReadFile("testdata/worker_start_bodies.json")
	if err != nil {
		t.Fatal(err)
	}
	golden := map[string]string{}
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	cases := workerStartCases()
	if len(golden) != len(cases) {
		t.Fatalf("%d recorded bodies for %d cases", len(golden), len(cases))
	}
	cfg, got := startRoute(t, http.StatusOK, `{"id":"ab12"}`)
	sessions := &daemonSessions{cfg: cfg}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg.Session.LLMBackend = c.defaultBackend
			if _, err := startLocalWorker(context.Background(), sessions, c.req, c.spec, c.defaultBackend, autonomouspkg.SpawnResult{}); err != nil {
				t.Fatal(err)
			}
			if sent := string((*got)[i].body); sent != golden[c.name] {
				t.Errorf("posted\n%s\nwant\n%s", sent, golden[c.name])
			}
		})
	}
}

// Design piece 66: the start answers with a handle, and the engine keeps what it kept before.
func TestWorkerStartKeepsWhatTheAnswerSays(t *testing.T) {
	answer, err := json.Marshal(&session.Session{
		ID: "ab12", FullID: "testhost-ab12", Hostname: "testhost",
		ComputeNodeRef: "node2", ProfileFallbackReason: "no such profile",
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := startRoute(t, http.StatusOK, string(answer))
	sessions := &daemonSessions{cfg: cfg}
	req := autonomouspkg.SpawnRequest{TaskID: "t1"}
	// The snapshot the caller took before the start must come back on the result.
	snapshot := autonomouspkg.SpawnResult{
		PreTaskSHA: "abc123", PreTaskUntrackedFiles: []string{"new.txt"}, PreTaskDirtyFiles: []string{"old.txt"},
	}

	res, err := startLocalWorker(context.Background(), sessions, req, "spec", "", snapshot)
	if err != nil {
		t.Fatal(err)
	}
	// A task records its worker by the short id.
	want := autonomouspkg.SpawnResult{
		SessionID: "ab12", ComputeNode: "node2", ProfileFallbackReason: "no such profile",
		PreTaskSHA: "abc123", PreTaskUntrackedFiles: []string{"new.txt"}, PreTaskDirtyFiles: []string{"old.txt"},
	}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("result = %+v, want %+v", res, want)
	}

	sessions.cfg, _ = startRoute(t, http.StatusTooManyRequests, "no free slot")
	res, err = startLocalWorker(context.Background(), sessions, req, "spec", "", snapshot)
	if err == nil || err.Error() != "session start: 429 Too Many Requests — no free slot" {
		t.Errorf("refused start: %v", err)
	}
	if !reflect.DeepEqual(res, autonomouspkg.SpawnResult{}) {
		t.Errorf("refused start result = %+v", res)
	}
}
