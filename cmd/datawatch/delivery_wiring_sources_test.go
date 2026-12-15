package main

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/delivery"
)

type sourceFixture struct {
	reqs       *delivery.Requests
	qstore     *autonomouspkg.QuestionStore
	amgr       *autonomouspkg.Manager
	projID     string
	dir        string
	logs       *bytes.Buffer
	daemonHook *int
}

func wireSourcesFixture(t *testing.T, delivered bool) *sourceFixture {
	t.Helper()
	cfg := deliveryTestConfig(t)
	if !delivered {
		off := false
		cfg.Delivery.Enabled = &off
	}
	dir := t.TempDir()
	qstore, err := autonomouspkg.NewQuestionStore(filepath.Join(cfg.DataDir, "questions.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	amgr, err := autonomouspkg.NewManager(t.TempDir(), autonomouspkg.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	amgr.SetProjectLinkProjectsFn(func() map[string]autonomouspkg.ProjectLinkProject {
		return map[string]autonomouspkg.ProjectLinkProject{"proj": {Dir: dir}}
	})
	reqs, err := delivery.OpenRequests(delivery.RequestOptions{
		Dir: filepath.Join(cfg.DataDir, "queue.d"), Key: []byte(strings.Repeat("k", 32))})
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	w := deliveryTestWiring()
	w.questions = qstore
	// The daemon installs its own question hook before the sources chain on; this counter stands in for it.
	daemonHook := 0
	qstore.SetChangeHook(func(c autonomouspkg.QuestionChange) { daemonHook++ })
	w.startRequests(ctx, deliveryDeps{cfg: cfg, autonomy: amgr, firstPassDelay: time.Hour}, reqs)
	return &sourceFixture{reqs: reqs, qstore: qstore, amgr: amgr, projID: "proj", dir: dir, logs: logs, daemonHook: &daemonHook}
}

func (f *sourceFixture) shadowLinesOf(kind string) []string {
	var out []string
	for _, line := range strings.Split(f.logs.String(), "\n") {
		if strings.Contains(line, "shadow request") && strings.Contains(line, "kind="+kind+" ") {
			out = append(out, line)
		}
	}
	return out
}

func (f *sourceFixture) shadowRecords(kind string) int {
	return len(f.shadowLinesOf(kind))
}

func (f *sourceFixture) answer(t *testing.T) {
	t.Helper()
	q, err := f.qstore.Raise(autonomouspkg.Question{
		Text: "ship it?", Context: autonomouspkg.QuestionContextNone, Default: "yes", SessionID: "host1-ab12",
		Options: []autonomouspkg.QuestionOption{{ID: "yes", Label: "yes"}, {ID: "no", Label: "no"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.qstore.Answer(q.ID, autonomouspkg.Answer{ChosenOptionID: "yes", Quote: "go ahead", Actor: "operator", Surface: "test"}); err != nil {
		t.Fatal(err)
	}
}

// 02-F007: request sources are wired one at a time in shadow (design piece 17).
func TestAnswerAndBugRequestSourcesAreWiredInShadow(t *testing.T) {
	const bugSpec = "fix the login crash: users report the session handler flak and no longer completes"
	f := wireSourcesFixture(t, true)

	f.answer(t)
	if got := f.shadowRecords("answer"); got != 1 {
		t.Fatalf("an operator answer recorded %d answer requests in shadow, want 1\nlog:\n%s", got, f.logs)
	}
	if *f.daemonHook == 0 {
		t.Fatalf("the daemon's own question hook did not run after the answer; the chain dropped it\nlog:\n%s", f.logs)
	}
	for _, line := range f.shadowLinesOf("answer") {
		for _, sub := range []string{"role=session", "scope=session:host1-ab12"} {
			if !strings.Contains(line, sub) {
				t.Fatalf("the answer shadow line lacks %q: %s", sub, line)
			}
		}
	}

	if _, err := f.amgr.CreatePRD(bugSpec, f.dir, "opencode", "", autonomouspkg.EffortNormal); err != nil {
		t.Fatal(err)
	}
	if got := f.shadowRecords("bug"); got != 1 {
		t.Fatalf("a filed bug recorded %d bug requests in shadow, want 1\nlog:\n%s", got, f.logs)
	}
	for _, line := range f.shadowLinesOf("bug") {
		if !strings.Contains(line, "role=supervisor") {
			t.Fatalf("a bug shadow line is not for the project supervisor: %s", line)
		}
	}

	if _, err := f.amgr.CreatePRD("write an operator howto for the new billing page layout", f.dir, "opencode", "", autonomouspkg.EffortNormal); err != nil {
		t.Fatal(err)
	}
	if got := f.shadowRecords("bug"); got != 1 {
		t.Fatalf("a feature filing made a bug request: %d recorded", got)
	}

	// A bug whose kind is set after create (the REST order) still records exactly one.
	prd, err := f.amgr.CreatePRD("add a dark theme option to the settings page", f.dir, "opencode", "", autonomouspkg.EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := autonomouspkg.NewAPI(f.amgr).SetPRDKind(prd.ID, "bug"); err != nil {
		t.Fatal(err)
	}
	if got := f.shadowRecords("bug"); got != 2 {
		t.Fatalf("a bug with its kind set after create recorded %d bug requests, want 2\nlog:\n%s", got, f.logs)
	}
	if n := len(f.reqs.Requests(delivery.RequestFilter{})); n != 0 {
		t.Fatalf("shadow put %d requests into the store where a holder could be sent them", n)
	}
}

// 02-F007: with the delivery check off, no request source records anything.
func TestAnswerAndBugRequestSourcesAreOffWithTheCheckOff(t *testing.T) {
	f := wireSourcesFixture(t, false)

	f.answer(t)
	if _, err := f.amgr.CreatePRD("fix the login crash: users report the session handler flak and no longer completes",
		f.dir, "opencode", "", autonomouspkg.EffortNormal); err != nil {
		t.Fatal(err)
	}
	if a, b := f.shadowRecords("answer"), f.shadowRecords("bug"); a != 0 || b != 0 {
		t.Fatalf("with the check off %d answer and %d bug requests were recorded", a, b)
	}
}

// 02-F007 piece 17: the same occurrence key is recorded once, not again.
func TestShadowSourceRecordsNothingWhenTheBookHoldsTheKey(t *testing.T) {
	logs := &bytes.Buffer{}
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	s := &shadowRequests{book: keyBook{has: true}, seen: map[string]bool{}}
	in := delivery.CreateInput{
		Kind: delivery.ReqBug, Role: delivery.RoleSupervisor,
		Scope: delivery.Scope{Kind: delivery.ScopeProject, ID: "proj"},
		Key:   "bug:rec-1:1",
	}
	_, created, err := s.Create(context.Background(), delivery.Caller{}, in)
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Fatalf("the shadow created a request whose key the book already holds")
	}
	if n := strings.Count(logs.String(), "shadow request"); n != 0 {
		t.Fatalf("the shadow recorded %d lines for a key the book already holds", n)
	}
}

type keyBook struct{ has bool }

func (b keyBook) Has(ctx context.Context, key string) (bool, error) { return b.has, nil }
