package main

import (
	"context"
	"testing"
	"time"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/compute"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/server"
)

// polledEvidence reports each pool check; a lane poll makes exactly one.
type polledEvidence chan struct{}

func (p polledEvidence) Check(context.Context) (autonomous.PoolEvidence, error) {
	select {
	case p <- struct{}{}:
	default:
	}
	return autonomous.PoolEvidence{}, nil
}

func restoreCapacityGlobals(t *testing.T) {
	t.Helper()
	budget, headroom, text := autonomousBudget, verifierHeadroomCache, capacityTextFn
	jAdmit, jTry, jFits, jChanged := judgeCapacityAdmit, judgeCapacityTryAdmit, judgeCapacityFits, judgeCapacityChanged
	jStarted, jLive := judgeSessionStarted, judgeLiveSession
	vAdmit, vTry, vFits, vChanged := verifierCapacityAdmit, verifierCapacityTryAdmit, verifierCapacityFits, verifierCapacityChanged
	vStarted, vSlot, vLive, vLoad := verifierSessionStarted, verifierCapacitySlotState, verifierLiveSession, verifierBackendLoad
	council := councilCapacityAdmit
	t.Cleanup(func() {
		autonomousBudget, verifierHeadroomCache, capacityTextFn = budget, headroom, text
		judgeCapacityAdmit, judgeCapacityTryAdmit, judgeCapacityFits, judgeCapacityChanged = jAdmit, jTry, jFits, jChanged
		judgeSessionStarted, judgeLiveSession = jStarted, jLive
		verifierCapacityAdmit, verifierCapacityTryAdmit, verifierCapacityFits, verifierCapacityChanged = vAdmit, vTry, vFits, vChanged
		verifierSessionStarted, verifierCapacitySlotState, verifierLiveSession, verifierBackendLoad = vStarted, vSlot, vLive, vLoad
		councilCapacityAdmit = council
	})
}

// Source: defect 526f0001 of feature 08-F038 (the ledger): GPU lanes follow the real engines.
// Only wireCapacity gives the Automaton manager that count, so this drives the daemon wiring.
func TestLaneEngineWiringCapsTheGPULanesAtTheNodeSlots(t *testing.T) {
	// No claude binary on PATH: the wiring's CLI probe finds nothing to run.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	restoreCapacityGlobals(t)

	cfg := config.DefaultConfig()
	cfg.DataDir = t.TempDir()
	cfg.Hostname = "test-host"
	mgr := wireTestManager(t, cfg)
	mgr.WithFakeTmux()

	const poolCap, engines = 3, 2
	reg, creg := nodeTestRegistries(t, []*inference.LLM{{
		Name: "pi-prompt", Kind: "pi-prompt", MaxInflight: poolCap,
		ComputeNodes: []string{"alpha", "beta"},
	}}, nil)
	for _, name := range []string{"alpha", "beta"} {
		if err := creg.Add(&compute.Node{Name: name, Kind: compute.KindLocal, SessionSlots: 1}); err != nil {
			t.Fatal(err)
		}
	}
	httpServer := server.New(&cfg.Server, cfg, "", cfg.DataDir, mgr, cfg.Hostname, nil)
	httpServer.SetInference(reg, nil)
	httpServer.SetComputeRegistry(creg)

	acfg := autonomous.DefaultConfig()
	acfg.LaneFill = autonomous.DefaultLaneFillConfig()
	acfg.LaneFill.PollSeconds = config.MinLaneFillPollSeconds
	amgr, err := autonomous.NewManager(cfg.DataDir, acfg, nil)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	wireCapacity(ctx, cfg, mgr, amgr, httpServer, newHeadroomWiring(cfg).Gate, func(alertspkg.Notice) {}, nil)

	coord := autonomous.NewCoordinator(amgr, duNoStarter{})
	coord.SetLaneCapSource(newLaneFillCapSource(httpServer.InferenceRegistry, nil))
	polled := make(polledEvidence, 1)
	coord.SetLaneFillEvidenceSource(polled)
	coord.SetReady()
	coord.Start()
	t.Cleanup(coord.Stop)

	// The second poll starting means the first has stored its status.
	for poll := 1; poll <= 2; poll++ {
		select {
		case <-polled:
		case <-time.After(time.Minute):
			t.Fatalf("lane poll %d did not run", poll)
		}
	}

	st := amgr.LaneFillStatus(1)
	if st.LastPollAt.IsZero() {
		t.Fatal("no poll stored a status")
	}
	if got := st.LaneCounts.GPU.Effective; got != engines {
		t.Fatalf("GPU lanes = %d with pool cap %d and %d engines, want %d (%+v)",
			got, poolCap, engines, engines, st.LaneCounts.GPU)
	}
}
