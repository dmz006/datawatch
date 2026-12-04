package pipeline

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/session"
)

// SessionStarter is the interface for creating sessions from the pipeline.
type SessionStarter interface {
	StartSession(task, projectDir, backend string) (string, error)
	GetSessionState(sessionID string) string
}

// admittingStarter can wait for capacity before it launches, and says when the
// wait is over.
type admittingStarter interface {
	StartSessionAdmitted(task, projectDir, backend string, admitted func() error) (string, error)
}

var _ admittingStarter = (*ManagerAdapter)(nil)

// stateLost is a task session a restart ended before it reported a result;
// stateTerminalLost is one whose terminal went while datawatch watched it.
const (
	stateLost         = "lost"
	stateTerminalLost = "terminal-lost"
)

// launch saves that task t is being started before anything of it can exist, so
// a launch cut off by a restart is never repeated. notSaved is that save failing.
func (e *Executor) launch(p *Pipeline, t *Task) (sessionID string, notSaved, err error) {
	mark := func() error {
		notSaved = e.saveWork(p, t.ID)
		return notSaved
	}
	if s, ok := e.starter.(admittingStarter); ok {
		sessionID, err = s.StartSessionAdmitted(t.Title, p.ProjectDir, e.backend, mark)
	} else if err = mark(); err == nil {
		sessionID, err = e.starter.StartSession(t.Title, p.ProjectDir, e.backend)
	}
	return sessionID, notSaved, err
}

// errLaunchCutOff is a launch the stopping daemon cut off part way.
var errLaunchCutOff = errors.New("the launch was cut off because datawatch is stopping")

// Executor manages pipeline lifecycle and dispatches tasks as sessions.
type Executor struct {
	mu        sync.RWMutex
	pipelines map[string]*Pipeline
	starter   SessionStarter
	backend   string
	onUpdate  func(*Pipeline) // callback for state changes

	// BL28 — quality-gate config; when Enabled, the executor captures
	// a baseline TestResult before the pipeline runs its first task,
	// and a second TestResult after completion. Regression gates the
	// success state when BlockOnRegression is set.
	qualityGates QualityGateConfig

	// projectRoots returns the directories a pipeline project directory may
	// lie under (server.allowed_project_roots and the always-allowed roots).
	// Nil means none: the quality gate then refuses every directory.
	projectRoots func() []string

	// journal keeps each run's start and end; nil keeps none.
	journal *Journal
}

// SetProjectRoots sets the source of the allowed project roots the quality
// gate checks its working directory against.
func (e *Executor) SetProjectRoots(fn func() []string) {
	e.projectRoots = fn
}

func (e *Executor) allowedRoots() []string {
	if e.projectRoots == nil {
		return nil
	}
	return e.projectRoots()
}

// SetQualityGates (BL28) configures test-regression gating.
func (e *Executor) SetQualityGates(cfg QualityGateConfig) {
	e.qualityGates = cfg
}

// NewExecutor creates a pipeline executor.
func NewExecutor(starter SessionStarter, defaultBackend string) *Executor {
	return &Executor{
		pipelines: make(map[string]*Pipeline),
		starter:   starter,
		backend:   defaultBackend,
	}
}

// SetOnUpdate sets a callback invoked when pipeline state changes.
func (e *Executor) SetOnUpdate(fn func(*Pipeline)) {
	e.onUpdate = fn
}

// Start validates and begins executing a pipeline.
func (e *Executor) Start(p *Pipeline) error {
	// Validate — check for cycles (BL39)
	if cycle := DetectCycles(p.Tasks); cycle != nil {
		return fmt.Errorf("circular dependency detected: %v", cycle)
	}

	// BL28 — capture pre-pipeline baseline when enabled.
	if e.qualityGates.Enabled && e.qualityGates.TestCommand != "" {
		result := RunTests(e.qualityGates.TestCommand, p.ProjectDir,
			e.qualityGates.EffectiveTimeout(), e.allowedRoots())
		p.baseline = &result
		log.Printf("[pipeline] %s quality-gate baseline: %d pass / %d fail",
			p.ID, result.PassCount, result.FailCount)
	}

	p.State = StateRunning
	// The start is saved before anything runs, so a restart can carry it on.
	if j := e.runJournal(); j != nil {
		saved, err := snapshot(p, "")
		if err == nil {
			err = j.begin(p.ID, time.Now(), saved)
		}
		if err != nil {
			return fmt.Errorf("pipeline not started: its start could not be saved: %w", err)
		}
	}

	e.mu.Lock()
	e.pipelines[p.ID] = p
	e.mu.Unlock()

	log.Printf("[pipeline] started %s: %s (%d tasks)", p.ID, p.Name, len(p.Tasks))
	go e.run(p)
	return nil
}

// run is the main execution loop for a pipeline.
func (e *Executor) run(p *Pipeline) {
	// Registered first so it runs last, after a recovered panic set the state.
	defer func() {
		// Still running means the daemon is stopping: the next start takes it up.
		if j := e.runJournal(); j != nil && p.State != StateRunning {
			j.end(p.ID, p.State, time.Now())
		}
	}()
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[pipeline] executor panic (recovered): %v", r)
			alerts.EmitSystem(alerts.LevelError, "Pipeline executor panic",
				fmt.Sprintf("pipeline %s (%s): %v", p.ID, p.Name, r))
			p.State = StateFailed
			if e.onUpdate != nil {
				e.onUpdate(p)
			}
		}
	}()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		<-ticker.C

		if p.State != StateRunning {
			return
		}

		// Check if any running tasks completed
		for _, t := range p.Tasks {
			if t.State == StateRunning && t.SessionID != "" {
				state := e.starter.GetSessionState(t.SessionID)
				switch state {
				case stateLost:
					// Only a stopping daemon sees this here: the next start pauses.
					return
				case stateTerminalLost:
					e.pause(p, terminalLostWhy(t))
					e.keep(p)
					log.Printf("[pipeline] %s paused: %s", p.ID, p.Error)
					alerts.EmitSystem(alerts.LevelWarn, "Pipeline paused",
						fmt.Sprintf("pipeline %s (%s) was paused: %s. Nothing more is started.", p.ID, p.Name, p.Error))
					if e.onUpdate != nil {
						e.onUpdate(p)
					}
					return
				case "complete":
					p.MarkCompleted(t.ID)
					e.keep(p)
					log.Printf("[pipeline] task %s completed (session %s)", t.ID, t.SessionID)
					if e.onUpdate != nil {
						e.onUpdate(p)
					}
				case "failed", "killed":
					p.MarkFailed(t.ID, "session "+state)
					log.Printf("[pipeline] task %s failed (session %s: %s)", t.ID, t.SessionID, state)
					alerts.EmitSystem(alerts.LevelWarn, "Pipeline task failed",
						fmt.Sprintf("task %s in pipeline %s failed (session %s: %s)", t.ID, p.Name, t.SessionID, state))
					if e.onUpdate != nil {
						e.onUpdate(p)
					}
					return
				}
			}
		}

		// Check if pipeline is complete
		if p.IsComplete() {
			// BL28 — compare post-pipeline test run against baseline.
			if e.qualityGates.Enabled && e.qualityGates.TestCommand != "" && p.baseline != nil {
				current := RunTests(e.qualityGates.TestCommand, p.ProjectDir,
					e.qualityGates.EffectiveTimeout(), e.allowedRoots())
				compare := EvaluateGate(*p.baseline, current, p.ProjectDir,
					e.qualityGates.EffectiveTimeout(), e.allowedRoots())
				if compare.Invalid {
					log.Printf("[pipeline] %s quality-gate INVALID (not a regression): %s", p.ID, compare.Summary)
				} else {
					log.Printf("[pipeline] %s quality-gate: %s", p.ID, compare.Summary)
				}
				if compare.Regression && e.qualityGates.BlockOnRegression {
					p.State = StateFailed
					p.Error = "quality_gate_regression: " + compare.Summary
					if e.onUpdate != nil {
						e.onUpdate(p)
					}
					return
				}
			}
			p.State = StateCompleted
			log.Printf("[pipeline] %s completed: all %d tasks done", p.ID, len(p.Tasks))
			if e.onUpdate != nil {
				e.onUpdate(p)
			}
			return
		}

		// Launch ready tasks (up to max parallel)
		ready := p.ReadyTasks()
		running := p.RunningCount()
		for _, t := range ready {
			if running >= p.MaxParallel {
				break
			}
			sessionID, notSaved, err := e.launch(p, t)
			if err := notSaved; err != nil {
				p.MarkFailed(t.ID, "not started: its launch could not be saved: "+err.Error())
				alerts.EmitSystem(alerts.LevelWarn, "Pipeline task not started",
					fmt.Sprintf("task %s in pipeline %s (%s) was not started: its launch could not be saved: %v", t.ID, p.ID, p.Name, err))
				if e.onUpdate != nil {
					e.onUpdate(p)
				}
				return
			}
			if errors.Is(err, session.ErrDaemonDraining) {
				// Nothing was started: the next start launches it.
				e.keep(p)
				return
			}
			if errors.Is(err, errLaunchCutOff) {
				return
			}
			if err != nil {
				p.MarkFailed(t.ID, err.Error())
				// A refusal that no retry can pass is the owner's to fix.
				var final interface{ NoRetry() bool }
				if errors.As(err, &final) && final.NoRetry() {
					alerts.EmitSystem(alerts.LevelWarn, "Pipeline task not started",
						fmt.Sprintf("task %s in pipeline %s (%s) was not started: %v", t.ID, p.ID, p.Name, err))
				}
				if e.onUpdate != nil {
					e.onUpdate(p)
				}
				return
			}
			p.MarkRunning(t.ID, sessionID)
			e.keep(p)
			running++
			log.Printf("[pipeline] launched task %s: %s (session %s)", t.ID, t.Title, sessionID)
			if e.onUpdate != nil {
				e.onUpdate(p)
			}
		}
	}
}

// Get returns a pipeline by ID.
func (e *Executor) Get(id string) *Pipeline {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.pipelines[id]
}

// List returns all pipelines.
func (e *Executor) List() []*Pipeline {
	e.mu.RLock()
	defer e.mu.RUnlock()
	result := make([]*Pipeline, 0, len(e.pipelines))
	for _, p := range e.pipelines {
		result = append(result, p)
	}
	return result
}

// Cancel cancels a pipeline by ID.
func (e *Executor) Cancel(id string) error {
	e.mu.RLock()
	p, ok := e.pipelines[id]
	e.mu.RUnlock()
	if !ok {
		return fmt.Errorf("pipeline %s not found", id)
	}
	p.Cancel()
	if j := e.runJournal(); j != nil {
		j.end(id, StateCancelled, time.Now())
	}
	log.Printf("[pipeline] %s cancelled", id)
	return nil
}
