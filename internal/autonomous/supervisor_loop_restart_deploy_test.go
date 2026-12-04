package autonomous

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/supervisorloop"
)

func restartDeployRig(t *testing.T, path string, deploys *int32, killed bool) (*coordHarness, *SupervisorLoopSteps, *slMemStore) {
	t.Helper()
	journal, err := supervisorloop.OpenJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	h := newCoordHarness(t, 1)
	store := &slMemStore{}
	eng := &supervisorloop.Engine{Settings: supervisorloop.DefaultSettings(), Clock: slClock{}, Store: store, Journal: journal}
	steps := NewSupervisorLoopSteps(h.c, eng, SupervisorLoopHooks{
		Deploy: func(context.Context) (string, error) {
			atomic.AddInt32(deploys, 1)
			if killed {
				h.m.BeginShutdown()
				return "", errors.New("sh exited -1")
			}
			return "restarted", nil
		},
	})
	return h, steps, store
}

func TestADeployKilledByARestartPausesAndAFinishedDeployIsNotRepeated(t *testing.T) {
	ship := func(h *coordHarness) {
		t.Helper()
		if _, err := h.m.RecordPRDShipped(h.prds[0].ID, "v1.2.3", time.Now(), "abc", ShippedSourceBackfill); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("a deploy killed by a restart is cut off, paused and not redeployed", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "j.json")
		var deploys int32
		h, steps, store := restartDeployRig(t, path, &deploys, true)
		ship(h)
		steps.RunPass(supervisorloop.WithPass(context.Background(), ""))
		if deploys != 1 {
			t.Fatalf("deploys before the restart = %d", deploys)
		}

		h2, steps2, store2 := restartDeployRig(t, path, &deploys, false)
		ship(h2)
		if err := steps2.Recover(); err != nil {
			t.Fatal(err)
		}
		steps2.RunPass(supervisorloop.WithPass(context.Background(), ""))
		if deploys != 1 {
			t.Fatalf("a deploy killed by a restart was deployed again: %d", deploys)
		}
		if len(store.byJob(stepDeployAfterShip)) != 0 {
			t.Errorf("the killed deploy was saved as a finished outcome: %+v", store.byJob(stepDeployAfterShip))
		}
		var paused bool
		for _, r := range store2.byJob(stepDeployAfterShip) {
			paused = paused || strings.Contains(r.Detail, "paused")
		}
		if !paused {
			t.Errorf("the pause was not reported: %+v", store2.byJob(stepDeployAfterShip))
		}
	})

	t.Run("a deploy that failed on its own is tried again", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "j.json")
		var deploys int32
		h, steps, store := restartDeployRig(t, path, &deploys, false)
		steps.hooks.Deploy = func(context.Context) (string, error) {
			atomic.AddInt32(&deploys, 1)
			return "", errors.New("restart refused")
		}
		ship(h)
		steps.RunPass(supervisorloop.WithPass(context.Background(), ""))
		steps.RunPass(supervisorloop.WithPass(context.Background(), ""))
		if deploys != 2 {
			t.Fatalf("a failed deploy was not retried: %d", deploys)
		}
		if rec := store.byJob(stepDeployAfterShip); rec[len(rec)-1].Outcome != supervisorloop.OutcomeError {
			t.Errorf("failed deploy outcome = %s", rec[len(rec)-1].Outcome)
		}
	})

	t.Run("a finished deploy is not repeated after a restart", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "j.json")
		var deploys int32
		h, steps, _ := restartDeployRig(t, path, &deploys, false)
		ship(h)
		steps.RunPass(supervisorloop.WithPass(context.Background(), ""))
		if deploys != 1 {
			t.Fatalf("first deploy count = %d", deploys)
		}

		h2, steps2, _ := restartDeployRig(t, path, &deploys, false)
		ship(h2)
		if err := steps2.Recover(); err != nil {
			t.Fatal(err)
		}
		steps2.RunPass(supervisorloop.WithPass(context.Background(), ""))
		if deploys != 1 {
			t.Fatalf("a finished deploy was deployed again after the restart: %d", deploys)
		}
	})
}
