package autonomous

import (
	"fmt"
	"testing"
)

// 05-F038: task saves are safe under concurrent readers (Store.WithLock). Stand-in for the autonomousVerify closure in package main:
// its own call sites are covered only by a later -race daemon run of a task through verification.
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
		{name: "startFailureTail", run: func(i int) { m.SetTaskStartFailureTail(task, []string{fmt.Sprintf("tail-%d", i)}) }},
		{name: "runnerEvidenceModel", run: func(i int) {
			m.SetTaskRunnerEvidence(task, &RunnerEvidence{Node: "node-a", Model: fmt.Sprintf("m%d", i)})
		}},
		{name: "evidenceLine", run: func(i int) {
			if i == 0 {
				m.SetTaskRunnerEvidence(task, &RunnerEvidence{Node: "node-b"})
			}
			m.UpdateTaskRunnerEvidence(task, func(ev *RunnerEvidence) { ev.Processes = append(ev.Processes, fmt.Sprintf("%d proc", i)) })
		}},
		{name: "clusterBranch", run: func(int) {
			m.RecordClusterWorkerBranch(prd, "datawatch/x", "https://example.invalid/r.git", "github", "main")
		}},
		{name: "clusterPush", run: func(i int) { m.RecordClusterWorkerPush(prd, task.ID, "datawatch/x", fmt.Sprintf("sha%d", i)) }},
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

	m.SetTaskRunnerEvidence(task, &RunnerEvidence{Node: "node-c"})
	m.UpdateTaskRunnerEvidence(task, func(ev *RunnerEvidence) { ev.Processes = append(ev.Processes, "kept") })
	after, _ := m.Store().TaskSnapshot(task.ID)
	if after.RunnerEvidence == nil || after.RunnerEvidence.Node != "node-c" || len(after.RunnerEvidence.Processes) != 1 {
		t.Errorf("RunnerEvidence = %+v, want node-c with one process", after.RunnerEvidence)
	}

	m.RecordClusterWorkerBranch(prd, "datawatch/second", "https://example.invalid/other.git", "gitlab", "dev")
	kept, _ := m.Store().SnapshotPRD(id)
	if kept.Git.Branch != "datawatch/x" || kept.Git.Provider != "github" {
		t.Errorf("a second worker replaced the Automaton's branch: %+v", kept.Git)
	}
	m.Store().WithLock(func() { prd.Git.Branch = "" })
	m.RecordClusterWorkerBranch(prd, "", "https://example.invalid/other.git", "gitlab", "dev")
	m.RecordClusterWorkerBranch(prd, "datawatch/y", "", "", "")
	last, _ := m.Store().SnapshotPRD(id)
	if last.Git.Branch != "datawatch/y" || last.Git.Provider != "github" || last.Git.URL != kept.Git.URL {
		t.Errorf("a worker with no project URL changed the repo: %+v", last.Git)
	}
}
