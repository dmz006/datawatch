package main

import (
	"context"
	"testing"

	"github.com/dmz006/datawatch/internal/workarea"
)

type verifierFolderAreas struct{ folder string }

func (a verifierFolderAreas) ForProject(context.Context, string) (workarea.Area, error) {
	return workarea.Area{}, nil
}

func (a verifierFolderAreas) ForTask(context.Context, string, string) (workarea.Area, error) {
	return workarea.Area{Place: workarea.Place{Machine: workarea.MachineLocal, Path: a.folder}}, nil
}

func (a verifierFolderAreas) ProjectOf(context.Context, workarea.Place) (string, bool) {
	return "", false
}

// Source: design card B3-09 task 8 (the resumed verifier's folder is asked of the work area); card B3-54T.
func TestVerifyingTaskDirAsksTheWorkArea(t *testing.T) {
	amgr, _, projectDir, prdID, taskID := verifierResumeFixture(t)
	prd, _ := amgr.Store().GetPRD(prdID)
	started := *prd.Story[0].Tasks[0].StartedAt

	if dir, since := verifyingTaskDir(amgr, prdID, taskID); dir != projectDir || !since.Equal(started) {
		t.Fatalf("nothing wired: dir %q since %v, want %q %v", dir, since, projectDir, started)
	}

	answered := t.TempDir()
	amgr.SetAreas(verifierFolderAreas{folder: answered})
	if dir, since := verifyingTaskDir(amgr, prdID, taskID); dir != answered || !since.Equal(started) {
		t.Fatalf("dir %q since %v, want %q %v", dir, since, answered, started)
	}
}
