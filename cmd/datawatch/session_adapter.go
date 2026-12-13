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
}

var _ sessionfacts.Sessions = (*daemonSessions)(nil)

// Start goes through the daemon's own start route: Manager.Start would skip admission, placement
// and model resolution.
func (d *daemonSessions) Start(ctx context.Context, req sessionfacts.StartRequest) (sessionfacts.Handle, error) {
	var none sessionfacts.Handle
	if req.Role != spendledger.RoleWorker {
		return none, fmt.Errorf("session start: no start is built for role %q", req.Role)
	}
	body, err := json.Marshal(d.startBody(req))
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

func (d *daemonSessions) startBody(req sessionfacts.StartRequest) map[string]any {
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
	claude := autonomousClaudeEffortApplies(res.Backend, d.cfg.Session.LLMBackend)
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
	alive := !s.State.IsTerminal()
	f.Alive = sessionfacts.AliveFact{Alive: alive, Source: sessionfacts.SourceRecord}
	f.LastActivity = sessionfacts.ActivityFact{At: autonomouspkg.SessionLastLifeAt(s), Source: sessionfacts.SourceRecord}
	out, read := recordedOutput(d.mgr, s.FullID)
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
			_, lost = lostWorker(d.mgr, s)
		}
		f.State.Lost = sessionfacts.LostMark{
			Mark:   sessionfacts.Mark{Set: lost != nil, Source: sessionfacts.SourceRecord},
			Reason: lost,
		}
	}
	if slices.Contains(wants, sessionfacts.WantStarted) {
		// AgentStarted may answer from the terminal's text or process, so it counts as a screen read.
		f.State.AgentStarted = sessionfacts.StartedMark{
			Mark: sessionfacts.Mark{Set: d.mgr.AgentStarted(s.FullID), Source: sessionfacts.SourceScreenBackup},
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

func (d *daemonSessions) End(_ context.Context, h sessionfacts.Handle, note sessionfacts.EndNote) error {
	if !note.RemoveRecord {
		return sessionEndFromAutonomous(d.mgr)(h.ID, note.Caller, note.Reason)
	}
	s, ok := d.mgr.GetSession(h.ID)
	if !ok {
		return nil
	}
	return d.mgr.Delete(s.FullID, false)
}

func (d *daemonSessions) Send(_ context.Context, h sessionfacts.Handle, in sessionfacts.Input) error {
	// No person asked for this input, so it must not reach the session as a person's typing.
	if !session.IsAutomatedInputSource(in.Source) {
		return fmt.Errorf("session send: source %q is not an automated input source", in.Source)
	}
	send := func() error { return d.mgr.SendInput(h.ID, in.Text, in.Source) }
	if in.HoldWhileBusy {
		return d.mgr.HoldIfBusy(h.ID, in.Text, in.Source, send)
	}
	return send()
}

func (d *daemonSessions) List(_ context.Context, f sessionfacts.Filter) ([]sessionfacts.Handle, error) {
	var out []sessionfacts.Handle
	for _, s := range d.mgr.ListSessions() {
		if f.AutomatonID != "" && s.PRDID != f.AutomatonID ||
			f.Name != "" && s.Name != f.Name ||
			f.LiveOnly && s.State.IsTerminal() {
			continue
		}
		out = append(out, sessionHandle(s))
	}
	return out, nil
}

func sessionHandle(s *session.Session) sessionfacts.Handle {
	return sessionfacts.Handle{
		ID: s.FullID, ShortID: s.ID, Machine: s.Hostname,
		StartedAt: s.CreatedAt, BackendFamily: s.BackendFamily, Role: s.SpendRole,
		Work: sessionfacts.Work{AutomatonID: s.PRDID, StoryID: s.StoryID, TaskID: s.TaskID},
		Node: s.ComputeNodeRef, ProfileFallbackReason: s.ProfileFallbackReason,
	}
}
