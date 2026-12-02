package supervisorloop

import "sync"

// Runner runs the supervisor pass for a wake batch with single-flight
// behavior: at most one run is active, and batches that arrive meanwhile are
// merged into exactly one queued follow-up that runs once the active run ends.
type Runner struct {
	run func(WakeBatch)

	mu      sync.Mutex
	running bool
	queued  *WakeBatch
	queuedK map[string]bool
	wg      sync.WaitGroup
	cur     string
	journal *Journal
}

// SetJournal makes the runner save its run and queued follow-up. Call it
// before the first Submit.
func (r *Runner) SetJournal(j *Journal) {
	r.journal = j
	if j != nil {
		j.setOnRelease(r.Resume)
	}
}

// Close stops a released pause from starting runs on this runner.
func (r *Runner) Close() {
	if r.journal != nil {
		r.journal.setOnRelease(nil)
	}
}

// Resume starts a saved run a restart or a pause left unfinished.
func (r *Runner) Resume() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running {
		return
	}
	if b, ok := r.claimLocked(); ok {
		r.running = true
		r.wg.Add(1)
		go r.loop(b)
	}
}

func (r *Runner) claimLocked() (WakeBatch, bool) {
	if r.journal == nil {
		return WakeBatch{}, false
	}
	b, queued, ok := r.journal.claim()
	if ok {
		r.cur = b.Run
		if len(queued) > 0 {
			r.mergeLocked(WakeBatch{Events: queued})
		}
	}
	return b, ok
}

// NewRunner builds a Runner that calls run for each batch it starts.
func NewRunner(run func(WakeBatch)) *Runner {
	return &Runner{run: run}
}

// Submit starts a run for the batch, or merges it into the queued follow-up
// when a run is already in progress. It never blocks on the run and never
// starts a second concurrent run. It reports whether a run started now.
func (r *Runner) Submit(b WakeBatch) bool {
	if len(b.Events) == 0 {
		return false
	}
	r.mu.Lock()
	if r.running {
		r.mergeLocked(b)
		if r.journal != nil {
			r.journal.setQueued(r.cur, r.queued.Events)
		}
		r.mu.Unlock()
		return false
	}
	if r.journal != nil {
		if r.journal.queueBehindPaused(b.Events) {
			r.mu.Unlock()
			return false
		}
		b.Run = r.journal.startRun(b.Events)
		r.cur = b.Run
	}
	r.running = true
	r.wg.Add(1)
	r.mu.Unlock()
	go r.loop(b)
	return true
}

// Wait blocks until the active run and any queued follow-up have finished.
func (r *Runner) Wait() { r.wg.Wait() }

// Running reports whether a run is in progress.
func (r *Runner) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

func (r *Runner) loop(b WakeBatch) {
	defer r.wg.Done()
	for {
		r.run(b)
		r.mu.Lock()
		if r.journal.Blocked(b.Run) {
			// The follow-up stays saved behind the unfinished run.
			r.queued, r.queuedK = nil, nil
			r.running = false
			r.mu.Unlock()
			return
		}
		var next WakeBatch
		if r.queued != nil {
			next = *r.queued
		}
		r.queued, r.queuedK = nil, nil
		if r.journal != nil {
			next.Run = r.journal.finishRun(b.Run, next.Events)
			r.cur = next.Run
		}
		if len(next.Events) == 0 {
			var ok bool
			if next, ok = r.claimLocked(); !ok {
				r.running = false
				r.mu.Unlock()
				return
			}
		}
		b = next
		r.mu.Unlock()
	}
}

// mergeLocked folds b into the single queued follow-up, dropping conditions
// already waiting in it.
func (r *Runner) mergeLocked(b WakeBatch) {
	if r.queued == nil {
		r.queued = &WakeBatch{}
		r.queuedK = map[string]bool{}
	}
	for _, ev := range b.Events {
		k := ev.Key()
		if r.queuedK[k] {
			continue
		}
		r.queuedK[k] = true
		r.queued.Events = append(r.queued.Events, ev)
	}
}
