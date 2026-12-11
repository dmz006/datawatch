package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/capacity"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/server"
	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/sessionfacts"
	"github.com/dmz006/datawatch/internal/spendledger"
)

var errSessionNotFound = errors.New("session not found")

type daemonSessions struct {
	mgr *session.Manager
	cfg *config.Config
	// engine is set after construction: the engine's manager is made later than the session manager.
	engine *autonomouspkg.Manager
}

var _ sessionfacts.Sessions = (*daemonSessions)(nil)

// Start goes through the daemon's own start route: Manager.Start would skip admission, placement
// and model resolution.
func (d *daemonSessions) Start(ctx context.Context, req sessionfacts.StartRequest) (sessionfacts.Handle, error) {
	var none sessionfacts.Handle
	if req.Role != spendledger.RoleWorker {
		return none, fmt.Errorf("session start: no start is built for role %q", req.Role)
	}
	body, err := json.Marshal(startBody(req, d.cfg.Session.LLMBackend))
	if err != nil {
		return none, fmt.Errorf("session start: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		loopbackBaseURL(d.cfg)+"/api/sessions/start", bytes.NewReader(body))
	if err != nil {
		return none, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set(server.InternalLaunchHeader, server.InternalLaunchValue(capacity.ClassWorker))
	httpReq.Header.Set(server.InternalModelUseHeader, string(inference.UseTask))
	if d.cfg.Server.Token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+d.cfg.Server.Token)
	}
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return none, err
	}
	defer resp.Body.Close() //nolint:errcheck
	rb, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return none, fmt.Errorf("session start: %s — %s", resp.Status, string(rb))
	}
	var rec session.Session
	_ = json.Unmarshal(rb, &rec)
	return sessionHandle(&rec), nil
}

func startBody(req sessionfacts.StartRequest, defaultBackend string) map[string]any {
	res := req.Resource
	body := map[string]any{
		"task":            req.Task,
		"project_dir":     req.Area.Place.Path,
		"project_profile": res.ProjectProfile,
		"backend":         res.Backend,
		"name":            req.Name,
		"effort":          res.Effort,
		"permission_mode": res.PermissionMode,
		"model":           res.Model,
		"thinking_level":  res.ThinkingLevel,
		"lsp_language":    res.LSPLanguage,
		"one_shot":        req.OneShot,
		"prd_id":          req.Work.AutomatonID,
		"task_id":         req.Work.TaskID,
		"story_id":        req.Work.StoryID,
		"scrub_tmux_env":  req.Env.ScrubTmux,
	}
	sessionAttr{AutomatonID: req.Work.AutomatonID, TaskID: req.Work.TaskID, Role: req.Role}.apply(body)
	if len(req.WriteScope) > 0 {
		body["write_scope"] = req.WriteScope
	}
	if res.Node != "" {
		body["compute_node"] = res.Node
		body["compute_node_advisory"] = res.NodeAdvisory
	}
	if req.TaskTitle != "" {
		body["task_title"] = req.TaskTitle
	}
	claude := autonomousClaudeEffortApplies(res.Backend, defaultBackend)
	if claude && res.ClaudeEffort != "" {
		body["claude_effort"] = res.ClaudeEffort
	}
	// The route reads an object here, so the text is the profile's own JSON.
	if claude && res.WorkerProfile != nil {
		body["worker_profile"] = res.WorkerProfile
	}
	if req.Git {
		body["git"] = true
	}
	if req.RequireExistingWorktree {
		body["require_existing_worktree"] = true
	}
	return body
}

func (d *daemonSessions) Facts(_ context.Context, h sessionfacts.Handle, wants ...sessionfacts.Want) (sessionfacts.Facts, error) {
	var f sessionfacts.Facts
	s, ok := d.mgr.GetSession(h.ID)
	if !ok {
		return f, fmt.Errorf("%w: %s", errSessionNotFound, h.ID)
	}
	alive := d.alive(s.FullID)
	f.Alive = sessionfacts.AliveFact{Alive: alive, Source: sessionfacts.SourceRecord}
	f.LastActivity = sessionfacts.ActivityFact{At: d.lastLife(s.FullID), Source: sessionfacts.SourceRecord}
	out, read := d.output(s.FullID)
	f.Output = sessionfacts.OutputFact{Read: read, Text: out, Source: sessionfacts.SourceRecord}
	f.State.Word, f.State.Since, f.State.Source = string(s.State), s.UpdatedAt, sessionfacts.SourceRecord
	f.State.FinishSignalled = sessionfacts.Mark{Set: d.mgr.FinishSignalled(s.FullID), Source: sessionfacts.SourceFinishSignal}
	tail, err := d.mgr.TailOutput(s.FullID, 200)
	f.State.CompletionLine = sessionfacts.Mark{
		Set:    err == nil && session.ExtractCompletionSummary(tail) != "",
		Source: sessionfacts.SourceScreenBackup,
	}
	if !alive {
		lost := workerLaunchFailure(s)
		if lost == nil {
			_, lost = d.lost(s.FullID)
		}
		f.State.Lost = sessionfacts.LostMark{
			Mark:   sessionfacts.Mark{Set: lost != nil, Source: sessionfacts.SourceRecord},
			Reason: lost,
		}
	}
	if slices.Contains(wants, sessionfacts.WantStarted) {
		// AgentStarted may answer from the terminal's text or process, so it counts as a screen read.
		f.State.AgentStarted = sessionfacts.StartedMark{
			Mark: sessionfacts.Mark{Set: d.agentStarted(s.FullID), Source: sessionfacts.SourceScreenBackup},
			Read: true,
		}
	}
	if slices.Contains(wants, sessionfacts.WantBusy) {
		if s.BackendFamily == "claude-code" {
			f.Busy = sessionfacts.BusyFact{Read: true, Busy: d.mgr.PaneBusy(s.FullID), Source: sessionfacts.SourceScreenBackup}
		} else {
			f.Busy = sessionfacts.BusyFact{Read: true, Busy: s.State == session.StateRunning, Source: sessionfacts.SourceChannel}
		}
	}
	if slices.Contains(wants, sessionfacts.WantWorkChanged) {
		fingerprint, head := workDirFingerprint(s.ProjectDir)
		f.WorkChanged = sessionfacts.WorkChangedFact{
			Read: fingerprint != "", Fingerprint: fingerprint, Head: head, Source: sessionfacts.SourceRecord,
		}
	}
	return f, nil
}

func (d *daemonSessions) adoptedFacts(ctx context.Context) func(sessionID string) (sessionfacts.Handle, sessionfacts.Facts, bool) {
	return func(sessionID string) (sessionfacts.Handle, sessionfacts.Facts, bool) {
		s, ok := d.mgr.GetSession(sessionID)
		if !ok {
			return sessionfacts.Handle{}, sessionfacts.Facts{}, false
		}
		h := sessionHandle(s)
		f, err := d.Facts(ctx, h)
		return h, f, err == nil
	}
}

func (d *daemonSessions) End(_ context.Context, h sessionfacts.Handle, note sessionfacts.EndNote) error {
	if !note.RemoveRecord {
		return d.kill(h.ID, note.Caller, note.Reason)
	}
	return d.removeRecord(h.ID)
}

func (d *daemonSessions) Send(_ context.Context, h sessionfacts.Handle, in sessionfacts.Input) error {
	// No person asked for this input, so it must not reach the session as a person's typing.
	if !session.IsAutomatedInputSource(in.Source) {
		return fmt.Errorf("session send: source %q is not an automated input source", in.Source)
	}
	return d.typeInto(h.ID, in.Text, in.Source, in.HoldWhileBusy)
}

func (d *daemonSessions) List(_ context.Context, f sessionfacts.Filter) ([]sessionfacts.Handle, error) {
	var out []sessionfacts.Handle
	for _, s := range d.mgr.ListSessions() {
		if f.AutomatonID != "" && s.PRDID != f.AutomatonID ||
			f.Name != "" && s.Name != f.Name ||
			f.LiveOnly && !d.alive(s.FullID) {
			continue
		}
		out = append(out, sessionHandle(s))
	}
	return out, nil
}

func (d *daemonSessions) kill(sessionID, caller, reason string) error {
	return sessionEndFromAutonomous(d.mgr)(sessionID, caller, reason)
}

func (d *daemonSessions) removeRecord(sessionID string) error {
	sess, ok := d.mgr.GetSession(sessionID)
	if !ok {
		return nil
	}
	return d.mgr.Delete(sess.FullID, false)
}

func (d *daemonSessions) deleteSession(sessionID string) {
	_ = d.removeRecord(sessionID)
}

func (d *daemonSessions) decomposeSessions(prdID string) []string {
	var ids []string
	for _, s := range d.mgr.ListSessions() {
		if s.PRDID == prdID && s.Name == "autonomous:decompose" &&
			s.State != session.StateComplete && s.State != session.StateFailed && s.State != session.StateKilled {
			ids = append(ids, s.FullID)
		}
	}
	return ids
}

func (d *daemonSessions) alive(sessionID string) bool {
	s, ok := d.mgr.GetSession(sessionID)
	if !ok {
		return false
	}
	return s.State != session.StateComplete &&
		s.State != session.StateFailed &&
		s.State != session.StateKilled
}

func (d *daemonSessions) lost(sessionID string) (bool, error) {
	s, _ := d.mgr.GetSession(sessionID)
	return lostWorker(d.mgr, s)
}

func (d *daemonSessions) lastOutput(sessionID string) (time.Time, bool) {
	s, ok := d.mgr.GetSession(sessionID)
	if !ok || s.UpdatedAt.IsZero() {
		return time.Time{}, false
	}
	return s.UpdatedAt, true
}

func (d *daemonSessions) output(sessionID string) (string, bool) {
	return recordedOutput(d.mgr, sessionID)
}

func (d *daemonSessions) agentStarted(sessionID string) bool {
	return d.mgr.AgentStarted(sessionID)
}

// adoptedState is not the state fact: it is empty for backends the start limit does not hold.
func (d *daemonSessions) adoptedState(sessionID string) string {
	return adoptedStartState(d.mgr)(sessionID)
}

func (d *daemonSessions) lastLife(sessionID string) time.Time {
	s, ok := d.mgr.GetSession(sessionID)
	if !ok {
		return time.Time{}
	}
	return autonomouspkg.SessionLastLifeAt(s)
}

func (d *daemonSessions) typeInto(sessionID, text, source string, holdWhileBusy bool) error {
	send := func() error { return d.mgr.SendInput(sessionID, text, source) }
	if holdWhileBusy {
		return d.mgr.HoldIfBusy(sessionID, text, source, send)
	}
	return send()
}

func (d *daemonSessions) continueAfterWait(sessionID string) error {
	line := "[automaton await-external] Your await-external cycle is complete — your capacity slot is live again and you have the project tree. Re-check the external condition you were waiting on (CI run, deploy, upstream review, …) and, if it has resolved, continue the task from where you left off toward its DATAWATCH_COMPLETE marker. If it has NOT resolved yet, emit the " + autonomouspkg.AwaitExternalMarker + " marker again and stop."
	return d.typeInto(sessionID, line, "automaton", true)
}

func (d *daemonSessions) continueLine(sessionID, line string) error {
	return d.typeInto(sessionID, line, "automaton", false)
}

func sessionHandle(s *session.Session) sessionfacts.Handle {
	return sessionfacts.Handle{
		ID: s.FullID, ShortID: s.ID, Machine: s.Hostname,
		StartedAt: s.CreatedAt, BackendFamily: s.BackendFamily, Role: s.SpendRole,
		Work: sessionfacts.Work{AutomatonID: s.PRDID, StoryID: s.StoryID, TaskID: s.TaskID},
		Node: s.ComputeNodeRef, ProfileFallbackReason: s.ProfileFallbackReason,
	}
}

// engineSetters is the part of the engine's manager that takes the session adapter.
type engineSetters interface {
	SetSessions(sessionfacts.Sessions)
	SetSessionKillerFn(func(sessionID, caller, reason string) error)
	SetDecomposeSessionsFn(func(prdID string) []string)
	SetSessionAliveFn(func(sessionID string) bool)
	SetSessionLostFn(func(sessionID string) (done bool, err error))
	SetSessionLastOutputFn(func(sessionID string) (time.Time, bool))
	SetSessionContinueFn(func(sessionID string) error)
	SetSessionContinueLineFn(func(sessionID, line string) error)
	SetSessionOutputFn(func(sessionID string) (output string, ok bool))
	SetSessionAgentStartedFn(func(sessionID string) bool)
	SetSessionStateFn(func(sessionID string) string)
	SetSessionLastLifeFn(func(sessionID string) time.Time)
	SetSessionDeleteFn(func(sessionID string))
}

func wireEngineSessions(e engineSetters, d *daemonSessions) {
	e.SetSessions(d)
	e.SetSessionKillerFn(d.kill)
	e.SetDecomposeSessionsFn(d.decomposeSessions)
	// Liveness for boot-time stuck-task reconciliation.
	e.SetSessionAliveFn(d.alive)
	e.SetSessionLostFn(d.lost)
	// Age gate for boot-resume: a live worker's last activity counts as PRD activity.
	e.SetSessionLastOutputFn(d.lastOutput)
	// Await-external: resume a parked worker; it keeps its own context.
	e.SetSessionContinueFn(d.continueAfterWait)
	// The coordinator tick prompts a session blocked on a question with the operator's decision.
	e.SetSessionContinueLineFn(d.continueLine)
	// Boot-resume: recorded output of a session that ended while the daemon was down.
	e.SetSessionOutputFn(d.output)
	// Boot-resume adopts a live session only once its agent has started.
	e.SetSessionAgentStartedFn(d.agentStarted)
	e.SetSessionStateFn(d.adoptedState)
	e.SetSessionLastLifeFn(d.lastLife)
	// Executor sessions are removed once their task is terminal.
	e.SetSessionDeleteFn(d.deleteSession)
}
