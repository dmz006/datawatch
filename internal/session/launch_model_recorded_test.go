// Source: feature 05-F018 — a launch or restart records the model the launch
// used on the session.

package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/llm"
	"github.com/dmz006/datawatch/internal/llm/backends/pi"
)

func TestLaunchRecordsModel_PiAndPiPrompt(t *testing.T) {
	for _, backend := range []string{"pi", "pi-prompt"} {
		t.Run(backend, func(t *testing.T) {
			b := &modelRecorder{effortRecorder: effortRecorder{name: backend}}
			prev, prevErr := llm.Get(backend)
			llm.Register(b)
			t.Cleanup(func() {
				if prevErr == nil {
					llm.Register(prev)
				}
			})
			mgr, _ := newTestManagerWithFake(t)
			setConfigured := func(model string) {
				cfg := &config.Config{}
				cfg.Pi.Model = model
				cfg.PiPrompt.Model = model
				mgr.SetConfig(cfg)
			}
			start := func(model string) *Session {
				t.Helper()
				s, err := mgr.Start(context.Background(), "task", "", t.TempDir(), &StartOptions{
					Backend: backend, BackendObj: b, LaunchFn: b.Launch, Model: model,
				})
				if err != nil {
					t.Fatalf("Start: %v", err)
				}
				return s
			}
			stored := func(s *Session) string {
				t.Helper()
				got, ok := mgr.store.Get(s.FullID)
				if !ok {
					t.Fatalf("session %s is not in the store", s.FullID)
				}
				return got.Model
			}
			restart := func(model string) *Session {
				t.Helper()
				sess := &Session{
					ID: "r001", FullID: "testhost-r001", Hostname: "testhost", TmuxSession: "cs-r001",
					BackendFamily: backend, Model: model, State: StateKilled, Task: "task",
					ProjectDir: t.TempDir(), CreatedAt: time.Now(), UpdatedAt: time.Now(),
					LogFile: t.TempDir() + "/r001.log",
				}
				if err := mgr.store.Save(sess); err != nil {
					t.Fatal(err)
				}
				out, err := mgr.Restart(context.Background(), sess.FullID)
				if err != nil {
					t.Fatalf("Restart: %v", err)
				}
				return out
			}

			setConfigured("configured-model")
			if s := start(""); s.Model != "configured-model" || stored(s) != "configured-model" {
				t.Errorf("start on the configured model recorded %q (stored %q), want %q", s.Model, stored(s), "configured-model")
			}
			if s := start("named-model"); s.Model != "named-model" {
				t.Errorf("start naming a model recorded %q, want %q", s.Model, "named-model")
			}
			if s := restart(""); s.Model != "configured-model" || stored(s) != "configured-model" {
				t.Errorf("restart on the configured model recorded %q (stored %q), want %q", s.Model, stored(s), "configured-model")
			}
		})
	}
}

// Source: docs/llm-backends.md, "The model a pi session records": A pi launch with no model is refused (datawatch does not let pi choose its own default)
func TestLaunchWithNoModelOnRealPiBackendsIsRefusedAndRecordsNoModel(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(string) llm.Backend
	}{{"pi", pi.New}, {"pi-prompt", pi.NewPrompt}} {
		t.Run(tc.name, func(t *testing.T) {
			b := tc.make("pi")
			prev, prevErr := llm.Get(tc.name)
			llm.Register(b)
			t.Cleanup(func() {
				if prevErr == nil {
					llm.Register(prev)
				}
			})
			mgr, _ := newTestManagerWithFake(t)
			mgr.SetConfig(&config.Config{})
			noModelRecorded := func() {
				t.Helper()
				for _, s := range mgr.store.List() {
					if s.Model != "" {
						t.Errorf("session %s records model %q, want none", s.FullID, s.Model)
					}
				}
			}

			_, err := mgr.Start(context.Background(), "task", "", t.TempDir(), &StartOptions{Backend: tc.name, BackendObj: b, LaunchFn: b.Launch})
			if !errors.Is(err, pi.ErrNoModel) {
				t.Fatalf("Start with no model = %v, want pi.ErrNoModel", err)
			}
			noModelRecorded()

			sess := &Session{
				ID: "r002", FullID: "testhost-r002", Hostname: "testhost", TmuxSession: "cs-r002",
				BackendFamily: tc.name, State: StateKilled, Task: "task",
				ProjectDir: t.TempDir(), CreatedAt: time.Now(), UpdatedAt: time.Now(),
				LogFile: t.TempDir() + "/r002.log",
			}
			if err := mgr.store.Save(sess); err != nil {
				t.Fatal(err)
			}
			if _, err := mgr.Restart(context.Background(), sess.FullID); !errors.Is(err, pi.ErrNoModel) {
				t.Fatalf("Restart with no model = %v, want pi.ErrNoModel", err)
			}
			noModelRecorded()
		})
	}
}
