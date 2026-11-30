package pipeline

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
)

// SessionStarter is the interface for creating sessions from the pipeline.
type SessionStarter interface {
	StartSession(task, projectDir, backend string) (string, error)
	GetSessionState(sessionID string) string
}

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
	baseline     *TestResult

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
		e.mu.Lock()
		e.baseline = &result
		e.mu.Unlock()
		log.Printf("[pipeline] %s quality-gate baseline: %d pass / %d fail",
			p.ID, result.PassCount, result.FailCount)
	}

	// The start is saved before anything runs, so a restart can list it.
	if j := e.runJournal(); j != nil {
		if err := j.begin(p.ID, time.Now()); err != nil {
			return fmt.Errorf("pipeline not started: its start could not be saved: %w", err)
		}
	}

	e.mu.Lock()
	e.pipelines[p.ID] = p
	p.State = StateRunning
	e.mu.Unlock()

	log.Printf("[pipeline] started %s: %s (%d tasks)", p.ID, p.Name, len(p.Tasks))
	go e.run(p)
	return nil
}

// run is the main execution loop for a pipeline.
func (e *Executor) run(p *Pipeline) {
	// Registered first so it runs last, after a recovered panic set the state.
	defer func() {
		if j := e.runJournal(); j != nil {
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
				case "complete":
					p.MarkCompleted(t.ID)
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
			if e.qualityGates.Enabled && e.qualityGates.TestCommand != "" && e.baseline != nil {
				current := RunTests(e.qualityGates.TestCommand, p.ProjectDir,
					e.qualityGates.EffectiveTimeout(), e.allowedRoots())
				compare := EvaluateGate(*e.baseline, current, p.ProjectDir,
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
			sessionID, err := e.starter.StartSession(t.Title, p.ProjectDir, e.backend)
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
