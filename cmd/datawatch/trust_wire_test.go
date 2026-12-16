package main

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/secfile"
	"github.com/dmz006/datawatch/internal/trust"
)

// Source: docs/datawatch-definitions.md, "Trust levels": a plain file is sealed at the start that turns encryption on
func TestTrustLevelDaemonStartSealsAPlainFile(t *testing.T) {
	for name, enabled := range map[string]bool{"delivery check on": true, "delivery check off": false} {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(func() { trustLevels = nil })
			cfg := deliveryTestConfig(t)
			cfg.Delivery.Enabled = &enabled
			path := filepath.Join(cfg.DataDir, "delivery", "trust.rec")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(`{"projects":{"alpha":{"land":{"level":"act"}}}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			start := func() {
				t.Helper()
				trustLevels = nil
				w := deliveryTestWiring()
				if err := w.openKey(cfg, []byte("pw")); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)
				if _, err := w.start(ctx, deliveryDeps{cfg: cfg, firstPassDelay: time.Hour}); err != nil {
					t.Fatal(err)
				}
				if got := trustLevels.Level("alpha", trust.Land); got != trust.Act {
					t.Fatalf("level = %q, want act (fault: %v)", got, trustLevels.Fault())
				}
			}
			start()
			data, err := os.ReadFile(path)
			if err != nil || !secfile.IsEncrypted(data) {
				t.Fatalf("the plain file was not sealed: %v", err)
			}
			start()
		})
	}
}

// Source: docs/datawatch-definitions.md, "Trust levels": every kind in every project starts at `record_only`
func TestTrustLevelDaemonStartWithoutAUsableKeyReadsRecordOnly(t *testing.T) {
	t.Cleanup(func() { trustLevels = nil })
	trustLevels = nil
	cfg := deliveryTestConfig(t)
	first := deliveryTestWiring()
	if err := first.openKey(cfg, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	if err := first.key.Commit(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.DataDir, "delivery", "trust.rec")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	plain := `{"projects":{"alpha":{"land":{"level":"act"}}}}`
	if err := os.WriteFile(path, []byte(plain), 0o600); err != nil {
		t.Fatal(err)
	}
	w := deliveryTestWiring()
	if err := w.openKeyAtStart(cfg, []byte("another password")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.start(context.Background(), deliveryDeps{cfg: cfg, firstPassDelay: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if got := trustLevels.Level("alpha", trust.Land); got != trust.RecordOnly {
		t.Fatalf("level = %q, want record_only", got)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != plain {
		t.Fatalf("the file was touched without a usable key: %q, %v", data, err)
	}
}

// Source: docs/datawatch-definitions.md, "Trust levels": a file that cannot be read is left as it is and no change is saved
func TestTrustLevelDaemonStartLogsAFileItCannotRead(t *testing.T) {
	for name, c := range map[string]struct {
		content string
		logged  bool
	}{"damaged": {"{half", true}, "sound": {`{"projects":{}}`, false}} {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(func() { trustLevels = nil })
			logs := &bytes.Buffer{}
			log.SetOutput(logs)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })
			cfg := deliveryTestConfig(t)
			off := false
			cfg.Delivery.Enabled = &off
			path := filepath.Join(cfg.DataDir, "delivery", "trust.rec")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(c.content), 0o600); err != nil {
				t.Fatal(err)
			}
			w := deliveryTestWiring()
			if _, err := w.start(context.Background(), deliveryDeps{cfg: cfg}); err != nil {
				t.Fatal(err)
			}
			said := strings.Contains(logs.String(), "[trust] "+path+" is left as it is, so every trust level reads record_only")
			if said != c.logged {
				t.Fatalf("logged = %v, want %v: %s", said, c.logged, logs)
			}
		})
	}
}
