package supervisorloop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
)

// WakeLineStep names the step of a wake run that types the wake line.
const WakeLineStep = "wake_line"

// Steps whose own saved state makes a repeat harmless: archive skips archived
// records; retry flags, disk alert time and the lane count are saved or absolute.
var repeatSafeSteps = map[string]bool{
	"close_finished_records": true, "retry_failed_infra": true,
	"cleanup_sweep": true, "lane_count": true,
}

// Steps that could act twice if repeated with no saved result.
var pauseOnCutSteps = map[string]bool{
	"deploy_after_ship": true, "apply_answers": true,
	"start_next_chain_step": true, "run_merge_until_conflict": true,
}

type openStep struct {
	ID      int       `json:"id"`
	Step    string    `json:"step"`
	Run     string    `json:"run,omitempty"`
	Started time.Time `json:"started"`
}

type savedRun struct {
	ID     string      `json:"id"`
	Events []WakeEvent `json:"events"`
	Done   []string    `json:"done,omitempty"`
	// Paused names the cut-off step the run waits on.
	Paused string      `json:"paused,omitempty"`
	Queued []WakeEvent `json:"queued,omitempty"`

	claimed, stopped bool
}

type journalState struct {
	Next int         `json:"next"`
	Open []openStep  `json:"open,omitempty"`
	Runs []*savedRun `json:"runs,omitempty"`
	// Held maps a paused step to what the operator is told.
	Held map[string]string `json:"held,omitempty"`
	// Deployed is the release deploy_after_ship last finished deploying.
	Deployed   string    `json:"deployed,omitempty"`
	DeployedAt time.Time `json:"deployed_at,omitempty"`
}

// Journal saves the supervisor-loop work that is under way: started steps,
// wake runs with their finished steps and queued follow-up, and paused steps.
type Journal struct {
	path string

	mu        sync.Mutex
	st        journalState
	onRelease func()
}

// OpenJournal reads the journal at path; a missing file is an empty journal.
func OpenJournal(path string) (*Journal, error) {
	j := &Journal{path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return j, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &j.st); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return j, nil
}

func (j *Journal) saveLocked() error {
	data, err := json.Marshal(j.st)
	if err != nil {
		return err
	}
	tmp := j.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, j.path)
}

func (j *Journal) logSaveLocked() {
	if err := j.saveLocked(); err != nil {
		log.Printf("[supervisor-loop] save the work under way: %v", err)
	}
}

func (j *Journal) runLocked(id string) *savedRun {
	for _, r := range j.st.Runs {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func (j *Journal) newRunLocked(events []WakeEvent) string {
	j.st.Next++
	id := strconv.Itoa(j.st.Next)
	j.st.Runs = append(j.st.Runs, &savedRun{ID: id, Events: events, claimed: true})
	return id
}

func (j *Journal) begin(step, run string, at time.Time) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.st.Next++
	id := j.st.Next
	j.st.Open = append(j.st.Open, openStep{ID: id, Step: step, Run: run, Started: at})
	if err := j.saveLocked(); err != nil {
		j.st.Open = j.st.Open[:len(j.st.Open)-1]
		return 0, err
	}
	return id, nil
}

// finish saves that a started step ended. A hand run also ends the step's
// pause, so the runs waiting on it carry on.
func (j *Journal) finish(id int, byHand bool) error {
	j.mu.Lock()
	var step, run string
	j.st.Open = slices.DeleteFunc(j.st.Open, func(o openStep) bool {
		if o.ID != id {
			return false
		}
		step, run = o.Step, o.Run
		return true
	})
	if r := j.runLocked(run); r != nil {
		r.Done = append(r.Done, step)
	}
	var released func()
	if _, held := j.st.Held[step]; held && byHand {
		delete(j.st.Held, step)
		for _, r := range j.st.Runs {
			if r.Paused == step {
				r.Paused = ""
				r.Done = append(r.Done, step)
				released = j.onRelease
			}
		}
	}
	err := j.saveLocked()
	j.mu.Unlock()
	if released != nil {
		released()
	}
	return err
}

// StepDone reports whether the wake run already finished the step.
func (j *Journal) StepDone(run, step string) bool {
	if j == nil {
		return false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	r := j.runLocked(run)
	return r != nil && slices.Contains(r.Done, step)
}

func (j *Journal) held(step string) (string, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	why, ok := j.st.Held[step]
	return why, ok
}

type cutStep struct {
	step, message string
	pause         bool
	started       time.Time
}

// recover turns every step left open by the last process into its verdict.
func (j *Journal) recover() ([]cutStep, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	var cuts []cutStep
	for _, o := range j.st.Open {
		c := cutStep{step: o.Step, started: o.Started}
		r := j.runLocked(o.Run)
		switch {
		case o.Step == WakeLineStep:
			c.pause = true
			c.message = "cut off by a daemon restart while typing the wake line; datawatch cannot tell that the session got it and will not type it again"
			if r != nil {
				c.message += ": " + wakeContent(r.Events)
				r.Done = append(r.Done, o.Step)
			}
		case pauseOnCutSteps[o.Step]:
			c.pause = true
			c.message = fmt.Sprintf("cut off by a daemon restart with no saved result; it may already have acted, so it is paused and not repeated. "+
				"Check what it did, then run it once with: datawatch supervisor-loop run %s", o.Step)
			if j.st.Held == nil {
				j.st.Held = map[string]string{}
			}
			j.st.Held[o.Step] = c.message
			if r != nil {
				r.Paused = o.Step
			}
		case repeatSafeSteps[o.Step]:
			c.message = "cut off by a daemon restart; it is safe to repeat and runs again"
		default:
			c.message = "cut off by a daemon restart before it saved a result; it is not run again by itself"
		}
		cuts = append(cuts, c)
	}
	j.st.Open = nil
	return cuts, j.saveLocked()
}

// Recover settles each step a restart cut off with a run record, and an alert
// when it pauses. Call it once, before any pass runs.
func (e *Engine) Recover(alert func(n alerts.Notice)) error {
	if e.Journal == nil {
		return nil
	}
	cuts, err := e.Journal.recover()
	for _, c := range cuts {
		log.Printf("[supervisor-loop] %s: %s", c.step, c.message)
		if e.Store != nil {
			now := e.Clock.Now()
			if serr := e.Store.Append(RunRecord{Job: c.step, Outcome: OutcomeError, Detail: c.message,
				Started: c.started, Finished: now, Duration: now.Sub(c.started)}); serr != nil && err == nil {
				err = serr
			}
		}
		if c.pause && alert != nil {
			alert(alerts.ExternalNotice(alerts.LevelWarn, "Supervisor loop: review needed", c.step+": "+c.message))
		}
	}
	return err
}

type passKey struct{}

// WithPass marks ctx as a daemon pass; run names its wake run, or is empty.
// A context without it is a run the operator asked for.
func WithPass(ctx context.Context, run string) context.Context {
	return context.WithValue(ctx, passKey{}, run)
}

func passFrom(ctx context.Context) (run string, pass bool) {
	run, pass = ctx.Value(passKey{}).(string)
	return run, pass
}

// Track saves that a step of a wake run started; call the result when it ends.
func (j *Journal) Track(run, step string, at time.Time) (func(), error) {
	if j == nil {
		return func() {}, nil
	}
	id, err := j.begin(step, run, at)
	if err != nil {
		return nil, err
	}
	return func() {
		if err := j.finish(id, false); err != nil {
			log.Printf("[supervisor-loop] save the end of %s: %v", step, err)
		}
	}, nil
}

// Stop keeps an unfinished wake run saved for the next daemon start.
func (j *Journal) Stop(run string) {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if r := j.runLocked(run); r != nil {
		r.stopped = true
	}
}

// Blocked reports whether the wake run must stay unfinished.
func (j *Journal) Blocked(run string) bool {
	if j == nil {
		return false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	r := j.runLocked(run)
	return r != nil && (r.Paused != "" || r.stopped)
}

func (j *Journal) startRun(events []WakeEvent) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	id := j.newRunLocked(events)
	j.logSaveLocked()
	return id
}

func (j *Journal) setQueued(run string, events []WakeEvent) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if r := j.runLocked(run); r != nil {
		r.Queued = slices.Clone(events)
		j.logSaveLocked()
	}
}

// queueBehindPaused adds events to the follow-up of a paused run, if any.
func (j *Journal) queueBehindPaused(events []WakeEvent) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, r := range j.st.Runs {
		if r.Paused == "" {
			continue
		}
		seen := map[string]bool{}
		for _, ev := range r.Queued {
			seen[ev.Key()] = true
		}
		for _, ev := range events {
			if !seen[ev.Key()] {
				seen[ev.Key()] = true
				r.Queued = append(r.Queued, ev)
			}
		}
		j.logSaveLocked()
		return true
	}
	return false
}

// finishRun drops an ended run and, in the same save, starts its follow-up.
func (j *Journal) finishRun(run string, next []WakeEvent) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.st.Runs = slices.DeleteFunc(j.st.Runs, func(r *savedRun) bool { return r.ID == run })
	id := ""
	if len(next) > 0 {
		id = j.newRunLocked(next)
	}
	j.logSaveLocked()
	return id
}

// claim hands out one saved run nothing is running. While any run is paused
// none is handed out.
func (j *Journal) claim() (batch WakeBatch, queued []WakeEvent, ok bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if slices.ContainsFunc(j.st.Runs, func(r *savedRun) bool { return r.Paused != "" }) {
		return WakeBatch{}, nil, false
	}
	for _, r := range j.st.Runs {
		if !r.claimed {
			r.claimed = true
			return WakeBatch{Events: r.Events, Run: r.ID}, r.Queued, true
		}
	}
	return WakeBatch{}, nil, false
}

func (j *Journal) setOnRelease(f func()) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.onRelease = f
}

// Deployed returns the release deploy_after_ship last finished deploying.
func (j *Journal) Deployed() string {
	if j == nil {
		return ""
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.st.Deployed
}

// SetDeployed saves the release a deploy finished and when.
func (j *Journal) SetDeployed(release string, at time.Time) {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.st.Deployed, j.st.DeployedAt = release, at
	j.logSaveLocked()
}
