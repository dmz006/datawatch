// Source: feature 05-F018 — a launch or restart records the model the launch
// used on the session, or "unknown" when no model can be known.

package session

import (
	"context"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/llm"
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

			setConfigured("")
			if s := start(""); s.Model != ModelUnknown || stored(s) != ModelUnknown {
				t.Errorf("start with no model known recorded %q (stored %q), want %q", s.Model, stored(s), ModelUnknown)
			}
			if s := restart(""); s.Model != ModelUnknown {
				t.Errorf("restart with no model known recorded %q, want %q", s.Model, ModelUnknown)
			}
			if got := b.last(); got != "" {
				t.Errorf("restart of an unknown-model record ran on %q, want no model", got)
			}

			setConfigured("configured-later")
			if s := restart(ModelUnknown); s.Model != "configured-later" {
				t.Errorf("restart of an unknown-model record recorded %q once a model is configured, want %q", s.Model, "configured-later")
			}
		})
	}
}
