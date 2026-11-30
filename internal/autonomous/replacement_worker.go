// A replacement worker's "before" picture already holds what an earlier worker
// of the task wrote, so "nothing changed" says nothing about the task then.

package autonomous

// HadEarlierWorker reports whether a worker was started for the task before
// the latest one. The two older counts cover a task whose earlier launch was
// made before WorkerLaunches was recorded.
func (t *Task) HadEarlierWorker() bool {
	return t.WorkerLaunches > 1 || t.AttemptsTotal > 1 || t.PriorAttemptCount > 0
}
