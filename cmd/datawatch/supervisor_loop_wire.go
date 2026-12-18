package main

import (
	"context"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/inference"
	metricsPkg "github.com/dmz006/datawatch/internal/metrics"
	"github.com/dmz006/datawatch/internal/server"
	"github.com/dmz006/datawatch/internal/session"
	statspkg "github.com/dmz006/datawatch/internal/stats"
	"github.com/dmz006/datawatch/internal/supervisorloop"
)

type supervisorLoopClock struct{}

func (supervisorLoopClock) Now() time.Time { return time.Now() }

// AfterFunc makes the clock a supervisorloop.WakeClock for the coalescer.
func (supervisorLoopClock) AfterFunc(d time.Duration, f func()) func() bool {
	return time.AfterFunc(d, f).Stop
}

// supervisorSessionAPI is the part of the session manager the wake path needs.
type supervisorSessionAPI interface {
	ListSessionsFiltered(f session.SessionFilter) []*session.Session
	SendInput(fullID, input, source string) error
	CapturePaneScrollback(fullID string, lines int) (string, error)
}

// supervisorWakePaneLines is how much of a session's pane is read to see
// whether it ends with a completion marker.
const supervisorWakePaneLines = 200

// supervisorWakeTarget says which session a wake may type into right now, and
// why. Only the designated session (supervisor_loop.wake.session) can be the
// target: a launch role or tag never makes a session one. It must be running
// or waiting for input, and its output must be readable and must not end with
// a completion marker.
func supervisorWakeTarget(sessions supervisorSessionAPI, designated string) supervisorloop.WakeTarget {
	t := supervisorloop.WakeTarget{Session: designated}
	none := func(code, reason string) supervisorloop.WakeTarget {
		t.Code, t.Reason = code, reason+"; nothing is typed"
		return t
	}
	if designated == "" {
		return none(supervisorloop.WakeTargetNoneDesignated, "no supervisor session is designated ("+supervisorloop.KeyWakeSession+" is empty)")
	}
	if sessions == nil {
		return none(supervisorloop.WakeTargetNotFound, "sessions are unavailable")
	}
	var full, short []*session.Session
	for _, s := range sessions.ListSessionsFiltered(session.SessionFilter{}) {
		switch {
		case s == nil:
		case s.FullID == designated:
			full = append(full, s)
		case s.ID == designated:
			short = append(short, s)
		}
	}
	if len(full) == 0 {
		full = short
	}
	switch {
	case len(full) == 0:
		return none(supervisorloop.WakeTargetNotFound, "designated session "+designated+" was not found")
	case len(full) > 1:
		return none(supervisorloop.WakeTargetAmbiguous, "more than one session has the id "+designated+"; designate the full id")
	}
	s := full[0]
	if s.State != session.StateRunning && s.State != session.StateWaitingInput {
		return none(supervisorloop.WakeTargetNotLive, "designated session "+s.FullID+" is "+string(s.State)+", not running or waiting for input")
	}
	pane, err := sessions.CapturePaneScrollback(s.FullID, supervisorWakePaneLines)
	if err != nil || strings.TrimSpace(pane) == "" {
		return none(supervisorloop.WakeTargetUnreadable, "the output of designated session "+s.FullID+" cannot be read")
	}
	if session.OutputEndsWithCompletion(pane) {
		return none(supervisorloop.WakeTargetCompleted, "the last output of designated session "+s.FullID+" ends with a completion marker")
	}
	t.Target, t.Code = s.FullID, supervisorloop.WakeTargetOK
	t.Reason = "designated by " + supervisorloop.KeyWakeSession + " and " + string(s.State)
	return t
}

// supervisorWakeDeps is what startSupervisorWake wires together.
type supervisorWakeDeps struct {
	Subscriber autonomouspkg.WakeSubscriber
	Settings   func() supervisorloop.Settings
	// Run runs one supervisor loop pass for a wake; nil means Steps.RunPass.
	Run      func(supervisorloop.WakeBatch)
	Steps    *autonomouspkg.SupervisorLoopSteps
	Sessions supervisorSessionAPI
	Record   *supervisorloop.WakeRecord
	Clock    supervisorloop.WakeClock
	// Stalls returns the current priority stall list; may be nil.
	Stalls func() []string
	// MemoryPath and MemoryKey save the wake memory across a restart.
	MemoryPath string
	MemoryKey  []byte
	// Journal saves wake runs across a restart; may be nil.
	Journal *supervisorloop.Journal
}

// target resolves the wake target from the live settings.
func (d supervisorWakeDeps) target() supervisorloop.WakeTarget {
	designated := ""
	if d.Settings != nil {
		designated = d.Settings().Wake.Session
	}
	return supervisorWakeTarget(d.Sessions, designated)
}

// startSupervisorWake registers the wake subscription set from the live
// supervisor_loop.wake settings and keeps it in step with them every `every`
// until ctx ends. With supervisor_loop.wake.enabled off nothing is registered
// and an event does nothing; turning it on registers the set within `every`.
func startSupervisorWake(ctx context.Context, d supervisorWakeDeps, every time.Duration) *server.SupervisorWakeController {
	run := d.Run
	if run == nil {
		run = func(b supervisorloop.WakeBatch) {
			if d.Steps != nil {
				d.Steps.RunWakePass(ctx, b.Run)
			}
		}
	}
	var send func(string, string) error
	if d.Sessions != nil {
		send = func(id, text string) error { return d.Sessions.SendInput(id, text, "supervisor-wake") }
	} else {
		send = func(string, string) error { return nil }
	}
	c := server.NewSupervisorWakeController(server.SupervisorWakeControllerConfig{
		Subscriber: d.Subscriber, Settings: d.Settings, Run: run,
		Session: func() string { return d.target().Target }, SendInput: send, Clock: d.Clock, Record: d.Record,
		Stalls: d.Stalls, MemoryPath: d.MemoryPath, MemoryKey: d.MemoryKey, Journal: d.Journal,
	})
	c.Start(ctx, every)
	return c
}

// supervisorLoopSettingsFrom reads the operator's supervisor_loop block. A bad
// key falls back to its default and is logged.
func supervisorLoopSettingsFrom(cfg *config.Config) supervisorloop.Settings {
	if cfg == nil {
		return supervisorloop.DefaultSettings()
	}
	s, reset := supervisorloop.ParseSettings(cfg.Autonomous.SupervisorLoop)
	for _, k := range reset {
		log.Printf("[supervisor-loop] setting %s is invalid or unknown; using its default", k)
	}
	return s
}

// daemonSupervisorLoopHooks are the loop's hooks as the daemon runs them: the
// merge and deploy steps are held by the merge run and deploy run switch, and
// each refusal goes to the audit log.
func daemonSupervisorLoopHooks(amgr *autonomouspkg.Manager, cfg *config.Config, settings func() supervisorloop.Settings, srv *server.HTTPServer) autonomouspkg.SupervisorLoopHooks {
	hooks := server.NewSupervisorLoopHooks(amgr, cfg, settings, srv.PlanRecordStore)
	srv.AuditSupervisorRunRefusals(&hooks)
	return hooks
}

// supervisorLoopTaskRetry resolves a held task through the API, the path the
// operator's retry takes: it wakes the live run or starts one. Nil without an
// API.
func supervisorLoopTaskRetry(aAPI *autonomouspkg.API) func(string, string, autonomouspkg.ReviewResolution, string) error {
	if aAPI == nil {
		return nil
	}
	return func(prdID, taskID string, req autonomouspkg.ReviewResolution, actor string) error {
		_, err := aAPI.ResolveTaskReview(prdID, taskID, req, actor)
		return err
	}
}

// wireSupervisorLoop registers the eight mechanical steps on the coordinator's
// idle tick and connects the escalator to the operator question queue. Run
// records go to supervisor_loop_runs.jsonl in the data directory.
//
// It also starts the event wake path: the 'supervisor-wake' subscription set
// follows supervisor_loop.wake.* live, and the scheduled check runs at
// supervisor_loop.wake.fallback_interval_minutes while the wake is on. The
// returned func stops the wake path (nil when nothing was wired).
func wireSupervisorLoop(coord *autonomouspkg.Coordinator, amgr *autonomouspkg.Manager, aAPI *autonomouspkg.API, cfg *config.Config, reg *inference.Registry, srv *server.HTTPServer, sessions supervisorSessionAPI, memoryKey []byte) func() {
	if coord == nil || amgr == nil || cfg == nil {
		return nil
	}
	settings := func() supervisorloop.Settings { return supervisorLoopSettingsFrom(cfg) }
	set := settings()
	store := supervisorloop.NewFileStore(filepath.Join(expandHome(cfg.DataDir), "supervisor_loop_runs.jsonl"), set.RunRetention)
	engine := &supervisorloop.Engine{
		Settings:  set,
		Escalator: amgr.SupervisorLoopEscalator(),
		Clock:     supervisorLoopClock{},
		Store:     store,
	}
	journal, jerr := supervisorloop.OpenJournal(filepath.Join(expandHome(cfg.DataDir), "supervisor_loop_inflight.json"))
	if jerr != nil {
		log.Printf("[supervisor-loop] the work under way cannot be read, so a restart is not carried on: %v", jerr)
	}
	engine.Journal = journal
	// Model jobs: oneshot calls go through the decision assistant's call path
	// (and its timeout) onto the LLM registry; session style starts a session.
	amgr.SetDecisionAssistantModelFn(gateModelCall(func() *inference.Registry { return reg }, inference.UseCheck, supervisorLoopAskFn(cfg, reg)))
	engine.Client = autonomouspkg.NewSupervisorModelClient(amgr, supervisorLoopSessionFn(cfg))
	jobs := &supervisorloop.ModelJobs{Engine: engine, SettingsFn: settings}
	amgr.SetSupervisorModelJobs(jobs)
	hooks := daemonSupervisorLoopHooks(amgr, cfg, settings, srv)
	hooks.ResolveTaskReview = supervisorLoopTaskRetry(aAPI)
	steps := autonomouspkg.NewSupervisorLoopSteps(coord, engine, hooks)
	if err := steps.Recover(); err != nil {
		log.Printf("[supervisor-loop] settle the work a restart cut off: %v", err)
	}
	coord.SetSupervisorLoopSteps(steps)
	// The standing check of closed work reads this host's deploy facts.
	amgr.SetOutcomeCheckEnv(autonomouspkg.OutcomeCheckEnv{
		DeploysAfterShip: steps.DeploysAfterShip,
		RunningVersion:   func() string { return Version },
	})
	wakeRecord := supervisorloop.NewWakeRecord(supervisorLoopClock{}, 0)
	steps.SetWakeRecord(wakeRecord)
	wireHousekeepingRepairs(coord, amgr, aAPI, cfg, steps, autonomouspkg.HousekeepingWiring{})
	wireGateRepair(amgr, cfg)
	if srv != nil {
		srv.SetSupervisorLoop(server.NewSupervisorLoopControl(steps, jobs, store))
		srv.SetSupervisorWake(wakeRecord)
	}
	ctx, cancel := context.WithCancel(context.Background())
	deps := supervisorWakeDeps{
		Subscriber: amgr, Settings: settings, Steps: steps, Sessions: sessions,
		Record: wakeRecord, Clock: supervisorLoopClock{}, Journal: journal,
		MemoryKey: memoryKey,
		Stalls: func() []string {
			var list []string
			for _, st := range amgr.PriorityStalls(time.Now()) {
				list = append(list, supervisorloop.WakeStallEntry(st.AutomatonID, st.BlockerCode))
			}
			return list
		},
	}
	if cfg != nil {
		deps.MemoryPath = filepath.Join(expandHome(cfg.DataDir), "supervisor_wake_memory.json")
	}
	if srv != nil {
		srv.SetSupervisorWakeTarget(deps.target)
	}
	wake := startSupervisorWake(ctx, deps, server.DefaultSupervisorWakeReconcile)
	return func() {
		cancel()
		wake.Close()
	}
}

// fillSupervisorLoopStats copies the loop's snapshot into the stats snapshot
// (WS broadcast, Monitor card).
func fillSupervisorLoopStats(s *statspkg.SystemStats, st supervisorloop.Stats) {
	s.SupervisorLoopEnabled = st.Enabled
	s.SupervisorLoopJobs = st.Jobs
	s.SupervisorLoopJobsEnabled = st.JobsEnabled
	s.SupervisorLoopRuns = st.Runs
	s.SupervisorLoopRunsOK = st.RunsOK
	s.SupervisorLoopRunsValidatorFail = st.RunsValidatorFail
	s.SupervisorLoopRunsEscalated = st.RunsEscalated
	s.SupervisorLoopRunsError = st.RunsError
	s.SupervisorLoopRetries = st.Retries
	s.SupervisorLoopLastRunAgeSeconds = st.LastRunAgeSeconds
}

// updateSupervisorLoopMetrics sets the Prometheus gauges from a stats snapshot.
func updateSupervisorLoopMetrics(s statspkg.SystemStats) {
	metricsPkg.SupervisorLoopRuns.WithLabelValues("ok").Set(float64(s.SupervisorLoopRunsOK))
	metricsPkg.SupervisorLoopRuns.WithLabelValues("validator_failed").Set(float64(s.SupervisorLoopRunsValidatorFail))
	metricsPkg.SupervisorLoopRuns.WithLabelValues("escalated").Set(float64(s.SupervisorLoopRunsEscalated))
	metricsPkg.SupervisorLoopRuns.WithLabelValues("error").Set(float64(s.SupervisorLoopRunsError))
	metricsPkg.SupervisorLoopJobsEnabled.Set(float64(s.SupervisorLoopJobsEnabled))
	metricsPkg.SupervisorLoopLastRunAge.Set(float64(s.SupervisorLoopLastRunAgeSeconds))
}

// wireGateRepair builds the gate repair engine, installs it on the Manager
// (so the REST, MCP, CLI, chat and web reads return live data) and the
// failed-gate repair runs the moment a script gate fails. The daemon passes
// the zero wiring; tests pass fakes. It returns nil when nothing was wired.
func wireGateRepair(amgr *autonomouspkg.Manager, cfg *config.Config) *autonomouspkg.GateRepairer {
	if amgr == nil || cfg == nil {
		return nil
	}
	w := autonomouspkg.GateRepairWiring{}
	if w.BudgetPath == "" {
		w.BudgetPath = filepath.Join(expandHome(cfg.DataDir), "gate_repair_budget.json")
	}
	return autonomouspkg.WireGateRepair(amgr, func() config.Config { return *cfg }, w)
}

// wireHousekeepingRepairs builds the housekeeping Repairer, installs it on the
// Manager (so the REST, MCP, CLI, chat and web reads return live data) and on
// the Coordinator (so it runs on the supervisor loop's schedule). base carries
// optional ops overrides (tests pass fakes); the daemon passes the zero value.
func wireHousekeepingRepairs(coord *autonomouspkg.Coordinator, amgr *autonomouspkg.Manager, aAPI *autonomouspkg.API, cfg *config.Config, steps *autonomouspkg.SupervisorLoopSteps, base autonomouspkg.HousekeepingWiring) *autonomouspkg.Repairer {
	if amgr == nil || cfg == nil {
		return nil
	}
	base.API = aAPI
	base.Steps = steps
	base.Manager = amgr
	base.Settings = func() config.HousekeepingRepairsConfig { return cfg.Autonomous.HousekeepingRepairs }
	base.Log = func(line string) { log.Printf("[housekeeping-repair] %s", line) }
	base.Alert = func(n alerts.Notice) {
		if sink := amgr.AlertSink(); sink != nil {
			sink(n)
		}
	}
	if base.StorePath == "" {
		base.StorePath = filepath.Join(expandHome(cfg.DataDir), "housekeeping_repairs.json")
	}
	rep := autonomouspkg.NewHousekeepingRepairer(base)
	amgr.SetHousekeepingRepairer(rep)
	coord.SetHousekeepingRepairer(rep)
	return rep
}
