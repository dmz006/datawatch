package autonomous

import (
	"fmt"
	"testing"
	"time"
)

// taskSaves are the writes the verification closure makes to a stored task
// and its PRD (cmd/datawatch/main.go, autonomousVerify).
var taskSaves = struct {
	startFailureTail func(m *Manager, task *Task, tail []string)
	runnerEvidence   func(m *Manager, task *Task, ev *RunnerEvidence)
	evidenceLine     func(m *Manager, task *Task, line string)
	clusterBranch    func(m *Manager, prd *PRD, branch, url, provider, base string)
	clusterPush      func(m *Manager, prd *PRD, taskID, branch, sha string)
}{
	startFailureTail: func(_ *Manager, task *Task, tail []string) { task.StartFailureTail = tail },
	runnerEvidence:   func(_ *Manager, task *Task, ev *RunnerEvidence) { task.RunnerEvidence = ev },
	evidenceLine: func(_ *Manager, task *Task, line string) {
		task.RunnerEvidence.Processes = append(task.RunnerEvidence.Processes, line)
	},
	clusterBranch: func(_ *Manager, prd *PRD, branch, url, provider, base string) {
		prd.Git.Branch, prd.Git.URL, prd.Git.Provider, prd.Git.BaseBranch = branch, url, provider, base
	},
	clusterPush: func(_ *Manager, prd *PRD, taskID, branch, sha string) {
		prd.Decisions = append(prd.Decisions, Decision{At: time.Now(), Kind: "git_worker_pushed", Actor: "autonomous",
			Note: fmt.Sprintf("task=%s branch=%s sha=%s", taskID, branch, sha)})
	},
}

// 05-F038: task saves are safe under concurrent readers (Store.WithLock: plain field writes to a stored PRD or Task go through it).
func TestConcurrentTaskSavesAreRaceFree(t *testing.T) {
	m, prd, task := newStoreRaceFixture(t)
	id := prd.ID
	m.Store().WithLock(func() { task.RunnerEvidence = &RunnerEvidence{Node: "n"} })

	runStoreRace(t, m, id, []raceWriter{
		{name: "lister", run: func(int) {
			for _, p := range m.Store().ListPRDs() {
				_, _ = m.Store().SnapshotPRD(p.ID)
			}
		}},
		{name: "startFailureTail", run: func(i int) { taskSaves.startFailureTail(m, task, []string{fmt.Sprintf("tail-%d", i)}) }},
		{name: "runnerEvidenceModel", run: func(i int) {
			taskSaves.runnerEvidence(m, task, &RunnerEvidence{Node: "node-a", Model: fmt.Sprintf("m%d", i)})
		}},
		{name: "evidenceLine", run: func(i int) {
			if i == 0 {
				taskSaves.runnerEvidence(m, task, &RunnerEvidence{Node: "node-b"})
			}
			taskSaves.evidenceLine(m, task, fmt.Sprintf("%d proc", i))
		}},
		{name: "clusterBranch", run: func(int) {
			taskSaves.clusterBranch(m, prd, "datawatch/x", "https://example.invalid/r.git", "github", "main")
		}},
		{name: "clusterPush", run: func(i int) { taskSaves.clusterPush(m, prd, task.ID, "datawatch/x", fmt.Sprintf("sha%d", i)) }},
		{name: "taskSnapshot", run: func(int) { _, _ = m.Store().TaskSnapshot(task.ID) }},
	})

	snap, ok := m.Store().TaskSnapshot(task.ID)
	if !ok {
		t.Fatal("task missing after the race")
	}
	if len(snap.StartFailureTail) != 1 || snap.StartFailureTail[0] != fmt.Sprintf("tail-%d", storeRaceIterations-1) {
		t.Errorf("StartFailureTail = %q, want the last write", snap.StartFailureTail)
	}
	if snap.RunnerEvidence == nil {
		t.Error("RunnerEvidence lost")
	}
	final, _ := m.Store().SnapshotPRD(id)
	if final.Git.Branch != "datawatch/x" || final.Git.URL == "" || final.Git.Provider != "github" || final.Git.BaseBranch != "main" {
		t.Errorf("cluster git fields lost: %+v", final.Git)
	}
	pushed := 0
	for _, d := range final.Decisions {
		if d.Kind == "git_worker_pushed" {
			pushed++
		}
	}
	if pushed == 0 {
		t.Error("no git_worker_pushed decision survived")
	}
}
