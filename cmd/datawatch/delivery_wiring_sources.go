// Request sources (delivery job 5: wakes, handover, replies, answers, bugs,
// schedules to a role, exit hooks). Job 4 leaves these two as no-ops and part A
// calls them, so that job 5 needs no job 4 file. Owner: job 5.

package main

import (
	"context"
	"log"
	"sync"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/reqsource"
)

// requestHolderStarter starts a project's defined supervisor for a waiting
// request. Nil: nothing is started.
func requestHolderStarter(deliveryDeps) delivery.HolderStarter { return nil }

// bugRequestRole is the one place that says who receives bug requests: the
// supervisor until the doer is ready, then this line changes.
const bugRequestRole = delivery.RoleSupervisor

// No new setting: the delivery check off is the one off switch (design section 13).
type requestSourceTrust int

const (
	trustOff requestSourceTrust = iota
	trustRecordOnly
)

func requestSourceTrustOf(cfg *config.Config) requestSourceTrust {
	if !cfg.Delivery.EnabledOn() {
		return trustOff
	}
	return trustRecordOnly
}

// Nothing is created at record only, so no holder can be sent anything.
type shadowRequests struct {
	book interface {
		Has(ctx context.Context, key string) (bool, error)
	}
	mu   sync.Mutex
	seen map[string]bool
	kept *shadowStore
}

func (s *shadowRequests) Create(ctx context.Context, _ delivery.Caller, in delivery.CreateInput) (delivery.RequestView, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	view := delivery.RequestView{Request: delivery.Request{ID: "shadow"}}
	if s.seen[in.Key] {
		return view, false, nil
	}
	has, err := s.book.Has(ctx, in.Key)
	if err != nil {
		return delivery.RequestView{}, false, err
	}
	s.seen[in.Key] = true
	if has {
		return view, false, nil
	}
	// The ask text is left out: it can hold what the operator wrote.
	log.Printf("[delivery] shadow request (recorded, not delivered): kind=%s role=%s scope=%s:%s key=%s ask_bytes=%d",
		in.Kind, in.Role, in.Scope.Kind, in.Scope.ID, in.Key, len(in.Content.Ask))
	s.kept.add(shadowRecord{Key: in.Key, Kind: in.Kind, Role: in.Role, Scope: in.Scope,
		At: time.Now().UTC(), AskBytes: len(in.Content.Ask)})
	return view, true, nil
}

// startRequestSources starts what creates requests, once the store is open.
func startRequestSources(ctx context.Context, d deliveryDeps, daemon delivery.RequestDaemon, key []byte, adopt bool) {
	if requestSourceTrustOf(d.cfg) == trustOff {
		return
	}
	kept := openShadowStore(shadowRecordPath(d.cfg), key, adopt)
	shadow := &shadowRequests{book: daemon, seen: kept.keys(), kept: kept}
	if d.questions != nil {
		d.questions.ChainChangeHook(func(c autonomouspkg.QuestionChange) { answerRequestSource(ctx, shadow, c) })
	}
	if d.autonomy != nil {
		d.autonomy.SetDefectFiledHook(func(f autonomouspkg.Defect) { bugRequestSource(ctx, shadow, d.autonomy, f) })
		wireDoerRequests(d.autonomy, shadow, d.cfg.Hostname)
	}
}

// A question with no session has nobody to answer.
func answerRequestSource(ctx context.Context, to reqsource.AnswerAskCreator, c autonomouspkg.QuestionChange) {
	if c.Kind != autonomouspkg.QuestionChangeAnswered || c.Answer == nil || c.Question.SessionID == "" {
		return
	}
	_, _, err := reqsource.SaveAnswerAsk(ctx, to, reqsource.AnswerAskInput{
		QuestionID: c.Question.ID, AnswerID: c.Answer.ID,
		Role:  delivery.RoleSession,
		Scope: delivery.Scope{Kind: delivery.ScopeSession, ID: c.Question.SessionID},
		Line:  autonomouspkg.BuildAnswerMarkerLine(c.Question, *c.Answer),
	})
	if err != nil {
		log.Printf("[delivery] answer request for question %s: %v", c.Question.ID, err)
	}
}

// The occurrence is always 1: a filed Automaton is one bug.
func bugRequestSource(ctx context.Context, to reqsource.BugAskCreator, m *autonomouspkg.Manager, f autonomouspkg.Defect) {
	project, _ := m.EffectiveProject(f.ID)
	_, _, err := reqsource.SaveBugAsk(ctx, to, reqsource.BugAskInput{
		IntakeRecordID: f.ID, Number: 1, ProjectID: project, ProjectDir: f.ProjectDir,
		Title: f.Title, Summary: f.Summary, Role: bugRequestRole,
	})
	if err != nil {
		log.Printf("[delivery] bug request for %s: %v", f.ID, err)
	}
}

var _ = requestHolderStarter
