// v7.0.0-alpha.34 #202 — Claude Code hook event ingestion + per-session
// status board state.
//
// Endpoints:
//
//	POST /api/sessions/<id>/hook-event                 — hook script POSTs an event
//	GET  /api/sessions/<id>/status                     — latest hook state + derived board
//
// Hook event shape (operator-spec'd .claude/sprint/state.json shape):
//
//	{
//	  "event":          "Stop" | "PostToolUse" | "UserPromptSubmit" | "SubagentStop" | ...
//	  "ts":             "RFC3339",
//	  "tool":           "Bash" | "Read" | "Edit" | ...    (PostToolUse only)
//	  "current_task":   "implement story 3 task 2"        (free text)
//	  "last_prompt":    "...",                            (UserPromptSubmit)
//	  "last_assistant": "...",                            (Stop)
//	  "sprint":         { ... },                          (whole .claude/sprint/state.json)
//	  "tests":          { "pass": 15, "fail": 0, ... },   (optional)
//	  "git":            { "branch": "...", "dirty": true } (optional)
//	}
//
// Detection augmentation + alert enrichment based on these events lands
// in alpha.34b — this cut stores + serves them so the PWA Status tab
// has data to display.

package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/auth"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/session"
)

// SessionHookEvent — one event from a session's hook script.
type SessionHookEvent struct {
	SessionID string         `json:"session_id"`
	Event     string         `json:"event"`
	Tool      string         `json:"tool,omitempty"`
	Timestamp time.Time      `json:"ts"`
	Payload   map[string]any `json:"payload,omitempty"` // arbitrary hook data
}

// TelemetryTask — one task entry from the tasks[] array in a hook payload.
// Status values: pending | in_progress | completed | failed.
// Daemon stamps started_at/completed_at/duration_ms on transitions.
type TelemetryTask struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	Status      string     `json:"status"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	DurationMs  int64      `json:"duration_ms,omitempty"`
}

// HookGuardrailVerdict — one guardrail result from the hook payload.
type HookGuardrailVerdict struct {
	Guardrail    string `json:"guardrail"`
	Outcome      string `json:"outcome"` // pass | warn | block
	Summary      string `json:"summary,omitempty"`
	Approved     bool   `json:"approved,omitempty"`
	ApprovalNote string `json:"approval_note,omitempty"`
}

// SessionTelemetry — structured telemetry derived from hook payloads.
// Accumulated in-memory per session; returned by GET /api/sessions/{id}/telemetry.
// Wiped when the session is deleted (ephemeral by design; persist_telemetry_on_stop
// config flag will flush to episodic memory on Stop — T06).
type SessionTelemetry struct {
	CurrentTask       string                 `json:"current_task,omitempty"`
	Tool              string                 `json:"tool,omitempty"`
	File              string                 `json:"file,omitempty"`
	Sprint            map[string]any         `json:"sprint,omitempty"`
	Tasks             []TelemetryTask        `json:"tasks,omitempty"`
	Tests             map[string]any         `json:"tests,omitempty"`
	Progress          float64                `json:"progress,omitempty"`
	GuardrailVerdicts []HookGuardrailVerdict `json:"guardrail_verdicts,omitempty"`
	ParentSessionID   string                 `json:"parent_session_id,omitempty"`
	FailedTaskBuf     []*SessionHookEvent    `json:"failed_task_buf,omitempty"`
	UpdatedAt         time.Time              `json:"updated_at"`
}

// SessionStatusBoard — derived board state for the PWA Status tab.
// Cards: current focus + Automata tree + tests + closed-tasks + council +
// skills + tracker + git.
type SessionStatusBoard struct {
	SessionID    string            `json:"session_id"`
	State        string            `json:"state"` // derived: running | waiting | idle | unknown
	CurrentFocus map[string]any    `json:"current_focus,omitempty"`
	Sprint       map[string]any    `json:"sprint,omitempty"`
	Tests        map[string]any    `json:"tests,omitempty"`
	Git          map[string]any    `json:"git,omitempty"`
	LastEvent    *SessionHookEvent `json:"last_event,omitempty"`
	IdleSince    *time.Time        `json:"idle_since,omitempty"`
	HookHealth   string            `json:"hook_health"` // alive | stale | missing
	Telemetry    *SessionTelemetry `json:"telemetry,omitempty"`
	// Automaton — structured PRD/story/task detail for autonomous task
	// sessions, built from daemon-side data (no hook payload needed).
	Automaton *SessionAutomatonDetail `json:"automaton,omitempty"`
	// MemoryCeiling — the effective memory ceiling of verification runs
	// (MB, source, enforcement path). Omitted when the daemon has no
	// autonomous manager.
	MemoryCeiling *SessionMemoryCeiling `json:"memory_ceiling,omitempty"`
	// Result — latest structured result payload posted by the agent for
	// this session (result panel; always set when a result is posted).
	Result    *session.ResultPayload `json:"result,omitempty"`
	UpdatedAt time.Time              `json:"updated_at"`
}

// hookEventStore — in-memory per-session hook state. Latest payload
// wins for each `sprint`/`tests`/`git` field; history kept for last 50.
type hookEventStore struct {
	mu        sync.RWMutex
	state     map[string]*SessionStatusBoard
	history   map[string][]*SessionHookEvent
	failedBuf map[string][]*SessionHookEvent // last 5 events before any task→failed
}

// setResult records the agent's latest structured result payload on the
// session's status board (creates the board if it has no hook events yet).
func (s *hookEventStore) setResult(sessionID string, p *session.ResultPayload) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.state[sessionID]
	if !ok {
		b = &SessionStatusBoard{SessionID: sessionID, State: "unknown", HookHealth: "missing"}
		s.state[sessionID] = b
	}
	b.Result = p
	b.UpdatedAt = time.Now().UTC()
}

// SetSessionResult records the agent's latest structured result payload on
// the session's status board. Shared by the REST result endpoint and the
// MCP post_result tool so both surfaces write the exact same board slot.
func SetSessionResult(sessionID string, p *session.ResultPayload) {
	globalHookStore.setResult(sessionID, p)
}

var globalHookStore = &hookEventStore{
	state:     map[string]*SessionStatusBoard{},
	history:   map[string][]*SessionHookEvent{},
	failedBuf: map[string][]*SessionHookEvent{},
}

const hookHistoryMax = 50
const failedBufMax = 5

// hookStaleAfter — alpha.36 GATE (operator 2026-05-10): bumped from 30s
// to 5 min. The 30s threshold was too aggressive for real-world tool
// cadence — a long Thinking turn (no PostToolUse) trivially exceeds 30s
// and falsely marked otherwise-installed hooks as "stale". 5 min better
// matches actual usage where the operator wants to know hooks aren't
// firing at all, not that the agent is just thinking hard.
const hookStaleAfter = 5 * time.Minute

func (s *hookEventStore) record(sessionID string, ev *SessionHookEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	board, ok := s.state[sessionID]
	if !ok {
		board = &SessionStatusBoard{SessionID: sessionID}
		s.state[sessionID] = board
	}
	board.LastEvent = ev
	board.UpdatedAt = time.Now().UTC()
	board.HookHealth = "alive"
	// Derive state from event kind.
	switch ev.Event {
	case "Stop", "SubagentStop":
		board.State = "waiting"
		now := time.Now().UTC()
		board.IdleSince = &now
	case "UserPromptSubmit":
		board.State = "running"
		board.IdleSince = nil
	case "PostToolUse", "PreToolUse":
		board.State = "running"
		board.IdleSince = nil
	}
	// Merge legacy map fields for backward compat with older hook scripts.
	if cf, ok := ev.Payload["current_focus"].(map[string]any); ok {
		board.CurrentFocus = cf
	}
	if sp, ok := ev.Payload["sprint"].(map[string]any); ok {
		board.Sprint = sp
	}
	if ts, ok := ev.Payload["tests"].(map[string]any); ok {
		board.Tests = ts
	}
	if gt, ok := ev.Payload["git"].(map[string]any); ok {
		board.Git = gt
	}
	// History buffer — update BEFORE mergeTelemetry so failed task buffer
	// captures the current event as context.
	hist := s.history[sessionID]
	hist = append(hist, ev)
	if len(hist) > hookHistoryMax {
		hist = hist[len(hist)-hookHistoryMax:]
	}
	s.history[sessionID] = hist
	// Structured telemetry — merge fields and stamp task transitions.
	if ev.Payload != nil {
		s.mergeTelemetry(board, ev)
	}
}

// mergeTelemetry extracts structured fields from the hook payload and
// merges them into board.Telemetry. Task transitions are daemon-stamped
// here: client sends status string; daemon computes started_at /
// completed_at / duration_ms by diffing successive payloads.
// Must be called with s.mu held.
func (s *hookEventStore) mergeTelemetry(board *SessionStatusBoard, ev *SessionHookEvent) {
	if board.Telemetry == nil {
		board.Telemetry = &SessionTelemetry{}
	}
	t := board.Telemetry
	now := time.Now().UTC()
	t.UpdatedAt = now

	if ct, ok := ev.Payload["current_task"].(string); ok && ct != "" {
		t.CurrentTask = ct
	}
	if ev.Tool != "" {
		t.Tool = ev.Tool
	}
	if f, ok := ev.Payload["file"].(string); ok && f != "" {
		t.File = f
	}
	if sp, ok := ev.Payload["sprint"].(map[string]any); ok {
		t.Sprint = sp
	}
	if ts, ok := ev.Payload["tests"].(map[string]any); ok {
		t.Tests = ts
	}
	if p, ok := ev.Payload["progress"].(float64); ok {
		t.Progress = p
	}
	if pid, ok := ev.Payload["parent_session_id"].(string); ok && pid != "" {
		t.ParentSessionID = pid
	}

	// Guardrail verdicts — replace on each event that carries them.
	if gvRaw, ok := ev.Payload["guardrail_verdicts"].([]any); ok {
		verdicts := make([]HookGuardrailVerdict, 0, len(gvRaw))
		for _, v := range gvRaw {
			if m, ok := v.(map[string]any); ok {
				var gv HookGuardrailVerdict
				gv.Guardrail, _ = m["guardrail"].(string)
				gv.Outcome, _ = m["outcome"].(string)
				gv.Summary, _ = m["summary"].(string)
				verdicts = append(verdicts, gv)
			}
		}
		t.GuardrailVerdicts = verdicts
	}

	// Tasks — merge by ID, stamp transitions server-side.
	tasksRaw, _ := ev.Payload["tasks"].([]any)
	if len(tasksRaw) == 0 {
		return
	}
	idx := make(map[string]int, len(t.Tasks))
	for i, tk := range t.Tasks {
		idx[tk.ID] = i
	}
	for _, raw := range tasksRaw {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		id, _ := m["id"].(string)
		if id == "" {
			continue
		}
		title, _ := m["title"].(string)
		status, _ := m["status"].(string)

		if i, exists := idx[id]; exists {
			prev := t.Tasks[i].Status
			t.Tasks[i].Title = title
			if prev != status {
				switch {
				case status == "in_progress" && t.Tasks[i].StartedAt == nil:
					ts := now
					t.Tasks[i].StartedAt = &ts
				case (status == "completed" || status == "failed") && t.Tasks[i].CompletedAt == nil:
					ts := now
					t.Tasks[i].CompletedAt = &ts
					if t.Tasks[i].StartedAt != nil {
						t.Tasks[i].DurationMs = now.Sub(*t.Tasks[i].StartedAt).Milliseconds()
					}
				}
				t.Tasks[i].Status = status
				if status == "failed" {
					hist := s.history[board.SessionID]
					start := len(hist) - failedBufMax
					if start < 0 {
						start = 0
					}
					buf := make([]*SessionHookEvent, len(hist[start:]))
					copy(buf, hist[start:])
					s.failedBuf[board.SessionID] = buf
					t.FailedTaskBuf = buf
				}
			}
		} else {
			tk := TelemetryTask{ID: id, Title: title, Status: status}
			if status == "in_progress" {
				ts := now
				tk.StartedAt = &ts
			}
			t.Tasks = append(t.Tasks, tk)
			idx[id] = len(t.Tasks) - 1
		}
	}
}

// appendVerdict adds a HookGuardrailVerdict to the session's telemetry.
// BL303 S3 T15 — called by handleSessionGuardrail after on-demand invocation.
func (s *hookEventStore) appendVerdict(sessionID string, v HookGuardrailVerdict) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.state[sessionID]
	if !ok {
		b = &SessionStatusBoard{
			SessionID:  sessionID,
			State:      "unknown",
			HookHealth: "missing",
			UpdatedAt:  time.Now().UTC(),
		}
		s.state[sessionID] = b
	}
	if b.Telemetry == nil {
		b.Telemetry = &SessionTelemetry{}
	}
	b.Telemetry.GuardrailVerdicts = append(b.Telemetry.GuardrailVerdicts, v)
	b.Telemetry.UpdatedAt = time.Now().UTC()
}

// approveVerdict marks a named guardrail verdict as operator-approved.
// Returns the updated telemetry, whether the named guardrail was found,
// and whether all blocking verdicts are now approved (session unblocked).
// GH#153 — Android Auto BL33 per-guardrail approval.
func (s *hookEventStore) approveVerdict(sessionID, guardrailName, note string) (*SessionTelemetry, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.state[sessionID]
	if !ok || b.Telemetry == nil {
		return nil, false, false
	}
	found := false
	for i := range b.Telemetry.GuardrailVerdicts {
		if b.Telemetry.GuardrailVerdicts[i].Guardrail == guardrailName {
			b.Telemetry.GuardrailVerdicts[i].Approved = true
			b.Telemetry.GuardrailVerdicts[i].ApprovalNote = note
			found = true
			break
		}
	}
	if !found {
		return nil, false, false
	}
	// Session is unblocked when no un-approved block verdicts remain.
	unblocked := true
	for _, v := range b.Telemetry.GuardrailVerdicts {
		if v.Outcome == "block" && !v.Approved {
			unblocked = false
			break
		}
	}
	b.Telemetry.UpdatedAt = time.Now().UTC()
	cp := *b.Telemetry
	return &cp, true, unblocked
}

func (s *hookEventStore) board(sessionID string) *SessionStatusBoard {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.state[sessionID]
	if !ok {
		return &SessionStatusBoard{
			SessionID:  sessionID,
			State:      "unknown",
			HookHealth: "missing",
			UpdatedAt:  time.Now().UTC(),
		}
	}
	c := *b
	// Recompute hook health on read.
	if !c.UpdatedAt.IsZero() && time.Since(c.UpdatedAt) > hookStaleAfter {
		c.HookHealth = "stale"
	}
	return &c
}

// Exactly this one capability: a wider grant that includes it is judged like any other.
func hookReportOnly(caps []string) bool {
	return len(caps) == 1 && caps[0] == federation.CapSessionsHookEvent
}

// The result route takes a session by full or short id, so this does too.
func (s *Server) ownHookEventRequest(r *http.Request, owner string) bool {
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/sessions/")
	sid, tail, _ := strings.Cut(rest, "/")
	if !ok || r.Method != http.MethodPost || sid == "" || tail != "hook-event" {
		return false
	}
	own := strings.TrimPrefix(owner, auth.HookTokenOwnerPrefix)
	if sid == own {
		return true
	}
	if s.manager == nil {
		return false
	}
	sess, found := s.manager.GetSession(sid)
	return found && sess.FullID == own
}

// handleSessionHookEvent — POST /api/sessions/<id>/hook-event
func (s *Server) handleSessionHookEvent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// The hook-report credential was matched to this session at sign-in; others need config:write.
	if !hookReportOnly(sessionCapsFromContext(r.Context())) && !s.fedCap(w, r, federation.CapConfigWrite) {
		return
	}
	sid := strings.TrimPrefix(r.URL.Path, "/api/sessions/")
	sid = strings.TrimSuffix(sid, "/hook-event")
	if sid == "" {
		http.Error(w, "session id required", http.StatusBadRequest)
		return
	}
	var body struct {
		Event   string         `json:"event"`
		Tool    string         `json:"tool,omitempty"`
		Payload map[string]any `json:"payload,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad json: "+err.Error(), http.StatusBadRequest)
		return
	}
	if body.Event == "" {
		http.Error(w, "event required", http.StatusBadRequest)
		return
	}
	ev := &SessionHookEvent{
		SessionID: sid,
		Event:     body.Event,
		Tool:      body.Tool,
		Timestamp: time.Now().UTC(),
		Payload:   body.Payload,
	}
	globalHookStore.record(sid, ev)
	// The board is the only thing a Stop or SubagentStop changes; the journal
	// line says so. Debug-gated inside NoteHookBoardEvent.
	s.manager.NoteHookBoardEvent(sid, body.Event)
	// BL303 S3 T12 — broadcast live hook update so PWA Status tab refreshes without polling.
	if s.hub != nil {
		go s.hub.BroadcastHookUpdate(sid, globalHookStore.board(sid))
	}
	// A finished subagent has just written its last usage: record it under
	// this session now instead of waiting for the next periodic scan.
	if body.Event == "SubagentStop" {
		go func() { _ = s.manager.ScanSubagentUsage(sid) }()
	}
	// Persist-on-stop: flush structured telemetry to episodic memory on Stop events.
	if (body.Event == "Stop" || body.Event == "SubagentStop") &&
		s.cfg != nil && s.cfg.Session.PersistTelemetryOnStop &&
		s.memoryBackend != nil {
		s.flushTelemetryToMemory(sid)
	}
	writeJSONOK(w, map[string]any{"ok": true, "session_id": sid, "event": body.Event})
}

// HookBoardFor — BL303. Returns a copy of the hook status board for a
// session, for in-process callers such as the MCP telemetry_list tool.
// Returns an empty board (HookHealth="missing") if the session has no
// recorded events yet.
func HookBoardFor(sessionID string) *SessionStatusBoard {
	return globalHookStore.board(sessionID)
}

// RecordHookEvent — alpha.34d #281. Public entry point for in-process
// callers (state-change handler, opencode-acp adapter, council runner,
// autonomous executor, ollama-direct dispatcher) to publish a hook
// event without going through the HTTP endpoint. Same store as
// /api/sessions/<id>/hook-event so the Status board, alert enrichment,
// and (future) detection augmentation all see them uniformly.
//
// Operator-rule (feedback_hook_parity_rule.md): every internally-
// controlled session backend MUST emit Start / Activity / Stop events.
// Use this from inside the daemon for backends without external hook
// scripts (everything except claude-code).
func RecordHookEvent(sessionID, event, tool string, payload map[string]any) {
	if sessionID == "" || event == "" {
		return
	}
	globalHookStore.record(sessionID, &SessionHookEvent{
		SessionID: sessionID,
		Event:     event,
		Tool:      tool,
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	})
}

// HookContextForAlert — alpha.34b #279. Returns a compact one-line
// suffix to append to alert bodies for needs_input notifications, when
// hook event data is fresh (<2 min old). Empty string when no useful
// context. Format: " · last tool: Bash · last assistant: 'I've added…'"
func HookContextForAlert(sessionID string) string {
	board := globalHookStore.board(sessionID)
	if board == nil || board.LastEvent == nil {
		return ""
	}
	if time.Since(board.UpdatedAt) > 2*time.Minute {
		return ""
	}
	out := ""
	if board.LastEvent.Tool != "" {
		out += " · last tool: " + board.LastEvent.Tool
	}
	if board.LastEvent.Payload != nil {
		if la, ok := board.LastEvent.Payload["last_assistant"].(string); ok && la != "" {
			snippet := la
			if len(snippet) > 80 {
				snippet = snippet[:77] + "…"
			}
			out += " · " + snippet
		}
	}
	return out
}

// handleSessionStatus — GET /api/sessions/<id>/status
func (s *Server) handleSessionStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.fedCap(w, r, federation.CapConfigRead) {
		return
	}
	sid := strings.TrimPrefix(r.URL.Path, "/api/sessions/")
	sid = strings.TrimSuffix(sid, "/status")
	if sid == "" {
		http.Error(w, "session id required", http.StatusBadRequest)
		return
	}
	board := globalHookStore.board(sid)
	if mc := s.sessionMemoryCeiling(); mc != nil {
		boardCopy := *board
		boardCopy.MemoryCeiling = mc
		board = &boardCopy
	}
	// Autonomous task sessions get an `automaton` block built from the
	// PRD/task store. v8.20.9 — when the agent sent no sprint payload, the
	// legacy `sprint` map is synthesized from the same data so older
	// mobile clients still show Automata info.
	if s.manager != nil && s.autonomousMgr != nil {
		if sess, ok := s.manager.GetSession(sid); ok {
			if detail := s.buildSessionAutomatonDetail(sess); detail != nil {
				// Copy so the global store isn't mutated.
				boardCopy := *board
				boardCopy.Automaton = detail
				if boardCopy.Sprint == nil {
					boardCopy.Sprint = legacySprintFromAutomaton(detail)
				}
				board = &boardCopy
			}
		}
	}
	writeJSONOK(w, board)
}

// handleSessionTelemetry — GET /api/sessions/<id>/telemetry
// Returns the structured telemetry for the session: task list with
// daemon-stamped timings, guardrail verdicts, sprint ancestry, tests,
// and the last 5 hook events before any task failure (for drill-down).
func (s *Server) handleSessionTelemetry(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.fedCap(w, r, federation.CapConfigRead) {
		return
	}
	sid := strings.TrimPrefix(r.URL.Path, "/api/sessions/")
	sid = strings.TrimSuffix(sid, "/telemetry")
	if sid == "" {
		http.Error(w, "session id required", http.StatusBadRequest)
		return
	}
	board := globalHookStore.board(sid)
	if board.Telemetry == nil {
		writeJSONOK(w, &SessionTelemetry{UpdatedAt: time.Now().UTC()})
		return
	}
	writeJSONOK(w, board.Telemetry)
}

// handleSessionGuardrail — POST /api/sessions/{id}/guardrail
// Runs a named guardrail against the session's project directory and
// appends the verdict to the session's telemetry. BL303 S3 T15.
func (s *Server) handleSessionGuardrail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.fedCap(w, r, federation.CapConfigWrite) {
		return
	}
	sid := strings.TrimPrefix(r.URL.Path, "/api/sessions/")
	sid = strings.TrimSuffix(sid, "/guardrail")
	if sid == "" {
		http.Error(w, "session id required", http.StatusBadRequest)
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad json: "+err.Error(), http.StatusBadRequest)
		return
	}
	if body.Name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	if s.autonomousMgr == nil {
		http.Error(w, "guardrail library not available", http.StatusServiceUnavailable)
		return
	}
	projectDir := ""
	if s.manager != nil {
		if sess, ok := s.manager.GetSession(sid); ok {
			projectDir = sess.ProjectDir
		}
	}
	rawVerdict, err := s.autonomousMgr.InvokeGuardrailByName(body.Name, projectDir)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Convert to HookGuardrailVerdict for telemetry storage (JSON round-trip).
	raw, _ := json.Marshal(rawVerdict)
	var hgv HookGuardrailVerdict
	_ = json.Unmarshal(raw, &hgv)
	if hgv.Guardrail == "" {
		hgv.Guardrail = body.Name
	}
	globalHookStore.appendVerdict(sid, hgv)
	if s.hub != nil {
		go s.hub.BroadcastHookUpdate(sid, globalHookStore.board(sid))
	}
	writeJSONOK(w, rawVerdict)
}

// handleSessionGuardrailApprove — POST /api/sessions/{id}/guardrail/{name}/approve
// Marks the named guardrail verdict as operator-approved so the session can
// proceed. Approval is scoped to the current session run (in-memory only).
// GH#153 — Android Auto BL33 per-guardrail block approval.
func (s *Server) handleSessionGuardrailApprove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.fedCap(w, r, federation.CapConfigWrite) {
		return
	}
	// Path: /api/sessions/{id}/guardrail/{name}/approve
	rest := strings.TrimPrefix(r.URL.Path, "/api/sessions/")
	rest = strings.TrimSuffix(rest, "/approve")
	slash := strings.LastIndex(rest, "/guardrail/")
	if slash < 0 {
		http.Error(w, "malformed path", http.StatusBadRequest)
		return
	}
	sid := rest[:slash]
	guardrailName := rest[slash+len("/guardrail/"):]
	if sid == "" || guardrailName == "" {
		http.Error(w, "session id and guardrail name required", http.StatusBadRequest)
		return
	}

	var body struct {
		Note string `json:"note,omitempty"`
	}
	if r.ContentLength > 0 {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}

	tel, found, unblocked := globalHookStore.approveVerdict(sid, guardrailName, body.Note)
	if !found {
		http.Error(w, "guardrail not found in session telemetry: "+guardrailName, http.StatusNotFound)
		return
	}
	if s.hub != nil {
		go s.hub.BroadcastHookUpdate(sid, globalHookStore.board(sid))
	}
	writeJSONOK(w, map[string]any{
		"guardrail":         guardrailName,
		"approved":          true,
		"session_unblocked": unblocked,
		"telemetry":         tel,
	})
}

// flushTelemetryToMemory serializes a session's structured telemetry to
// episodic memory. Called on Stop when persist_telemetry_on_stop=true.
func (s *Server) flushTelemetryToMemory(sessionID string) {
	board := globalHookStore.board(sessionID)
	if board == nil || board.Telemetry == nil {
		return
	}
	t := board.Telemetry
	// Build a compact human-readable summary for the memory content.
	done, failed := 0, 0
	for _, tk := range t.Tasks {
		switch tk.Status {
		case "completed":
			done++
		case "failed":
			failed++
		}
	}
	summary := fmt.Sprintf("Session %s telemetry: %d tasks (%d done, %d failed)",
		sessionID, len(t.Tasks), done, failed)
	if t.CurrentTask != "" {
		summary += "; last task: " + t.CurrentTask
	}
	// Marshal full telemetry as JSON content.
	raw, err := json.Marshal(t)
	if err != nil {
		return
	}
	projectDir := ""
	if s.manager != nil {
		if sess, ok := s.manager.GetSession(sessionID); ok {
			projectDir = sess.ProjectDir
		}
	}
	_, _ = s.memoryBackend.Save(projectDir, string(raw), summary, "telemetry", sessionID, nil)
}
