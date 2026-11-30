package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/server"
	"github.com/dmz006/datawatch/internal/usagecalc"
)

// loopAdmission is a burn guard admission seam that changes nothing.
type loopAdmission struct{}

func (loopAdmission) InflightCap(string) int                  { return 3 }
func (loopAdmission) SetInflight(string, int) error           { return nil }
func (loopAdmission) RouteBackend(string, string, bool) error { return nil }
func (loopAdmission) HoldNewWork(string, string, bool) error  { return nil }

// TestAutoLanesLoopReadsTheLiveGuard runs the hourly loop as main wires it, on a real
// server, usage service and burn guard: it takes the ladder's points used and week average
// while the guard is on, and the usage advice once the guard is switched off.
func TestAutoLanesLoopReadsTheLiveGuard(t *testing.T) {
	for _, c := range []struct {
		name            string
		percent, tokens float64 // a reading 5h into the week, and the tokens after it
		switchOff       bool
		want            int
	}{
		{"10 percent at 5h and 80 points of tokens", 10, 80, false, 1},
		{"20 percent at 5h then idle", 20, 0, false, 3},
		{"20 percent at 5h then idle, guard switched off", 20, 0, true, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := time.Now().UTC()
			reset := now.Add(-92 * time.Hour).Truncate(time.Minute)
			readAt := reset.Add(5 * time.Hour)
			dir, transcripts := t.TempDir(), t.TempDir()
			var lines []string
			for i := 0; i < 10; i++ {
				at := readAt.Add(time.Duration(i+1) * now.Sub(readAt) / 12)
				lines = append(lines, fmt.Sprintf(`{"type":"assistant","timestamp":"%s","requestId":"r%d","message":{"id":"m%d","usage":{"cache_creation_input_tokens":%d,"cache_read_input_tokens":0}}}`,
					at.Format(time.RFC3339), i, i, max(int(c.tokens*1e5), 1)))
			}
			if err := os.MkdirAll(filepath.Join(transcripts, "-p"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(transcripts, "-p", "s.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			cfg := config.DefaultConfig()
			cfg.DataDir = dir
			cfg.Usage.Calculator.ResetWeekday = strings.ToLower(reset.Weekday().String())
			cfg.Usage.Calculator.ResetTime = reset.Format("15:04")
			cfg.Usage.Calculator.ResetZone = "UTC"
			cfg.Usage.Calculator.AutoLanes = true
			cfg.Usage.Calculator.AutoLanesMax = 3
			cfg.Usage.BurnGuard.Enabled, cfg.Usage.BurnGuard.RefitOnReading = true, false
			cfg.Usage.BurnGuard.CacheWritePointsPerMillion, cfg.Usage.BurnGuard.CacheReadPointsPerMillion = 1, 0.0000001

			hs := server.New(&cfg.Server, cfg, "", dir, nil, "test-host", nil)
			reg := inference.NewRegistry()
			if err := reg.Add(&inference.LLM{Name: "claude", Kind: inference.KindClaudeCode, MaxInflight: 2}); err != nil {
				t.Fatal(err)
			}
			hs.SetInference(reg, nil)
			if err := hs.AttachUsageCalculator(nil); err != nil {
				t.Fatal(err)
			}
			if _, err := hs.UsageCalculator().AddReading(context.Background(), usagecalc.Reading{At: readAt, Percent: &c.percent, Source: usagecalc.SourceTyped}); err != nil {
				t.Fatal(err)
			}
			if err := hs.AttachBurnGuard(loopAdmission{}, burnGuardSessions{}, transcripts); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { autonomouspkg.SetBurnGuardLimits(nil) })

			// The guard's first tick, then no more.
			guardCtx, stopGuard := context.WithCancel(context.Background())
			defer stopGuard()
			hs.StartBurnGuard(guardCtx)
			waitFor(t, "the guard's first tick", func() bool {
				st, ok := hs.BurnGuardStatus()
				return ok && st.LastProjection != nil && st.LastDecision != nil
			})
			stopGuard()
			if c.switchOff {
				cfg.Usage.BurnGuard.Enabled = false
			}

			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				defer close(done)
				startAutoLanesLoop(ctx, cfg, hs, nil, dir)
			}()
			var entries []usagecalc.AutoLanesLogEntry
			waitFor(t, "the loop's first pass", func() bool {
				logStore, err := usagecalc.OpenAutoLanesLog(dir)
				if err != nil {
					return false
				}
				entries = logStore.Entries()
				return len(entries) > 0
			})
			cancel()
			<-done
			if entries[0].To != c.want {
				t.Fatalf("the loop set %d lanes, want %d: %s", entries[0].To, c.want, entries[0].Reason)
			}
		})
	}
}
