// The run journal keeps each pipeline's start and end. What carries an unended
// one over a restart is in a second file: the journal itself holds no content.

package pipeline

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/secfile"
)

// RunRecord is what is kept of one pipeline run: IDs, state and times.
type RunRecord struct {
	ID        string     `json:"id"`
	State     State      `json:"state"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	// Interrupted marks a run that had not ended when the daemon started.
	Interrupted bool `json:"interrupted,omitempty"`
}

// maxRuns bounds the journal; completed runs go first.
const maxRuns = 1000

type journalFile struct {
	Version int         `json:"version"`
	Runs    []RunRecord `json:"runs"`
}

type savedRun struct {
	Pipeline json.RawMessage `json:"pipeline"`
	// Launching is the task whose launch has begun and has not answered.
	Launching string      `json:"launching,omitempty"`
	Baseline  *TestResult `json:"baseline,omitempty"`
}

type workFile struct {
	Version int                 `json:"version"`
	Runs    map[string]savedRun `json:"runs"`
}

// Journal is the saved list of pipeline runs.
type Journal struct {
	mu   sync.Mutex
	path string
	key  []byte
	runs []RunRecord
	work map[string]savedRun
	// beforeWrite saves the key first: what an unsaved key seals is lost.
	beforeWrite func() error
}

func (j *Journal) workPath() string { return j.path + ".work" }

func (j *Journal) read(path string, adoptPlain bool) ([]byte, bool, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- the daemon's own data file
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("pipeline journal: %w", err)
	}
	plain := !secfile.IsEncrypted(data)
	switch {
	case !plain && j.key == nil:
		return nil, false, fmt.Errorf("pipeline journal %s is sealed and there is no key", path)
	case !plain:
		if data, err = secfile.Decrypt(data, j.key); err != nil {
			return nil, false, fmt.Errorf("pipeline journal: %w", err)
		}
	case j.key != nil && !adoptPlain:
		return nil, false, fmt.Errorf("pipeline journal %s is plain in a sealed store", path)
	}
	return data, plain && j.key != nil, nil
}

func (j *Journal) loadWork(adoptPlain bool) error {
	data, seal, err := j.read(j.workPath(), adoptPlain)
	if err != nil || data == nil {
		return err
	}
	var f workFile
	if err := json.Unmarshal(data, &f); err != nil {
		return fmt.Errorf("pipeline journal %s: %w", j.workPath(), err)
	}
	j.work = f.Runs
	if seal {
		if err := j.writeWork(j.work); err != nil {
			return fmt.Errorf("pipeline journal: %w", err)
		}
	}
	return nil
}

// NewJournal opens the journal at path, sealing it with key when set. Runs
// still marked running are marked interrupted. A journal that cannot be read
// is an error and is left as it is. With a key, a plain journal is sealed at
// once when adoptPlain says secure mode is being turned on, and is an error
// otherwise.
func NewJournal(path string, key []byte, adoptPlain bool, beforeWrite ...func() error) (*Journal, error) {
	j := &Journal{path: path, key: key}
	if len(beforeWrite) > 0 {
		j.beforeWrite = beforeWrite[0]
	}
	if err := j.loadWork(adoptPlain); err != nil {
		return nil, err
	}
	data, seal, err := j.read(path, adoptPlain)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return j, nil
	}
	var f journalFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("pipeline journal %s: %w", path, err)
	}
	j.runs = f.Runs
	changed := seal
	for i := range j.runs {
		if j.runs[i].EndedAt == nil && !j.runs[i].Interrupted {
			j.runs[i].Interrupted, changed = true, true
		}
	}
	if changed {
		if err := j.save(j.runs); err != nil {
			return nil, fmt.Errorf("pipeline journal: %w", err)
		}
	}
	return j, nil
}

// Records returns the saved runs, oldest first.
func (j *Journal) Records() []RunRecord {
	j.mu.Lock()
	defer j.mu.Unlock()
	return append([]RunRecord(nil), j.runs...)
}

func (j *Journal) save(runs []RunRecord) error {
	data, err := json.Marshal(journalFile{Version: 1, Runs: runs})
	if err != nil {
		return err
	}
	return j.write(j.path, data)
}

func (j *Journal) write(path string, data []byte) error {
	if j.beforeWrite != nil {
		if err := j.beforeWrite(); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return secfile.WriteFileDurable(path, data, 0o600, j.key)
}

func (j *Journal) writeWork(work map[string]savedRun) error {
	data, err := json.Marshal(workFile{Version: 1, Runs: work})
	if err != nil {
		return err
	}
	return j.write(j.workPath(), data)
}

// IDs can repeat, so only the newest run with an ID is acted on.
func (j *Journal) newest(id string) int {
	for i := len(j.runs) - 1; i >= 0; i-- {
		if j.runs[i].ID == id {
			return i
		}
	}
	return -1
}

// A nil run removes the saved one. The caller holds j.mu.
func (j *Journal) putWork(id string, run *savedRun) error {
	next := make(map[string]savedRun, len(j.work)+1)
	for k, v := range j.work {
		next[k] = v
	}
	if run != nil {
		next[id] = *run
	} else {
		delete(next, id)
	}
	if err := j.writeWork(next); err != nil {
		return err
	}
	j.work = next
	return nil
}

func (j *Journal) update(id string, run savedRun) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if i := j.newest(id); i < 0 || j.runs[i].EndedAt != nil {
		return nil
	}
	return j.putWork(id, &run)
}

func (j *Journal) cutOff() []savedRun {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []savedRun
	for i, r := range j.runs {
		if run, ok := j.work[r.ID]; ok && r.Interrupted && r.EndedAt == nil && j.newest(r.ID) == i {
			out = append(out, run)
		}
	}
	return out
}

func (j *Journal) carriedOn(id string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	i := j.newest(id)
	if i < 0 {
		return
	}
	j.runs[i].Interrupted, j.runs[i].State = false, StateRunning
	if err := j.save(j.runs); err != nil {
		log.Printf("[pipeline] %s: that it was resumed could not be saved: %v", id, err)
	}
}

// begin saves the start of a run and what a restart needs to carry it on.
func (j *Journal) begin(id string, at time.Time, run savedRun) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.putWork(id, &run); err != nil {
		return err
	}
	next := append(append([]RunRecord(nil), j.runs...), RunRecord{ID: id, State: StateRunning, StartedAt: at.UTC()})
	for i := 0; len(next) > maxRuns && i < len(next); {
		if next[i].State == StateCompleted {
			next = append(next[:i], next[i+1:]...)
			continue
		}
		i++
	}
	if len(next) > maxRuns {
		next = next[len(next)-maxRuns:]
	}
	if err := j.save(next); err != nil {
		return err
	}
	j.runs = next
	return nil
}

// end saves how the newest run with id ended, and drops its saved work. Only a
// cancel ends a run that is still marked interrupted.
func (j *Journal) end(id string, state State, at time.Time) {
	j.mu.Lock()
	defer j.mu.Unlock()
	i := j.newest(id)
	if i < 0 {
		return
	}
	r := &j.runs[i]
	if r.EndedAt != nil || (r.Interrupted && state != StateCancelled) {
		return
	}
	t := at.UTC()
	r.State, r.EndedAt, r.Interrupted = state, &t, false
	if err := j.save(j.runs); err != nil {
		// It stays open on disk, so a restart resumes it.
		log.Printf("[pipeline] %s: the end could not be saved: %v", id, err)
		return
	}
	if _, ok := j.work[id]; ok {
		if err := j.putWork(id, nil); err != nil {
			log.Printf("[pipeline] %s: its saved tasks could not be removed: %v", id, err)
		}
	}
}

func snapshot(p *Pipeline, launching string) (savedRun, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	data, err := json.Marshal(p)
	return savedRun{Pipeline: data, Launching: launching, Baseline: p.baseline}, err
}

func (e *Executor) saveWork(p *Pipeline, launching string) error {
	j := e.runJournal()
	if j == nil {
		return nil
	}
	run, err := snapshot(p, launching)
	if err != nil {
		return err
	}
	return j.update(p.ID, run)
}

// keep saves progress. When it cannot, the older record stays, which at worst
// pauses the pipeline at the next start and never repeats a launch.
func (e *Executor) keep(p *Pipeline) {
	if err := e.saveWork(p, ""); err != nil {
		log.Printf("[pipeline] %s: its progress could not be saved: %v", p.ID, err)
	}
}

// Resume carries on every pipeline a restart cut off. Call it once, after the
// previous run's sessions are taken up: it reads their states.
func (e *Executor) Resume() {
	j := e.runJournal()
	if j == nil {
		return
	}
	for _, run := range j.cutOff() {
		p := &Pipeline{}
		if err := json.Unmarshal(run.Pipeline, p); err != nil {
			log.Printf("[pipeline] a saved pipeline cannot be read and is not resumed: %v", err)
			continue
		}
		p.baseline = run.Baseline
		paused := p.State == StatePaused
		why := ""
		if !paused {
			why = e.unknownOutcome(p, run.Launching)
		}
		if why != "" {
			e.pause(p, why)
		}
		e.mu.Lock()
		e.pipelines[p.ID] = p
		e.mu.Unlock()
		switch {
		case why != "":
			e.keep(p)
			log.Printf("[pipeline] %s paused after a restart: %s", p.ID, why)
			alerts.EmitSystem(alerts.LevelWarn, "Pipeline paused",
				fmt.Sprintf("pipeline %s (%s) was paused after a restart: %s. Nothing more is started.", p.ID, p.Name, why))
		case !paused:
			j.carriedOn(p.ID)
			log.Printf("[pipeline] %s resumed after a restart", p.ID)
			go e.run(p)
		}
	}
}

// pause stops a pipeline that cannot show what a task did. A task that already
// reported it was done keeps that result.
func (e *Executor) pause(p *Pipeline, why string) {
	for _, t := range p.Tasks {
		if t.State == StateRunning && e.starter.GetSessionState(t.SessionID) == "complete" {
			p.MarkCompleted(t.ID)
		}
	}
	p.State, p.Error = StatePaused, why
}

func terminalLostWhy(t *Task) string {
	return fmt.Sprintf("task %s was running in session %s, whose terminal was lost before it reported a result; running it again could repeat what it already did", t.ID, t.SessionID)
}

func (e *Executor) unknownOutcome(p *Pipeline, launching string) string {
	if launching != "" {
		return fmt.Sprintf("task %s was being started when datawatch stopped, and whether it started is not known", launching)
	}
	for _, t := range p.Tasks {
		if t.State != StateRunning {
			continue
		}
		switch e.starter.GetSessionState(t.SessionID) {
		case "unknown":
			return fmt.Sprintf("task %s was running in session %s, which has no record now, so whether it finished is not known", t.ID, t.SessionID)
		case stateTerminalLost:
			return terminalLostWhy(t)
		case stateLost:
			return fmt.Sprintf("task %s was running in session %s, which the restart ended before it reported a result; running it again could repeat what it already did", t.ID, t.SessionID)
		}
	}
	return ""
}

// SetJournal records the start and end of every pipeline in j.
func (e *Executor) SetJournal(j *Journal) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.journal = j
}

func (e *Executor) runJournal() *Journal {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.journal
}
