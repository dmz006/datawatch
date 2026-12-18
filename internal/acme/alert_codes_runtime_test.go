package acme

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/go-acme/lego/v4/certificate"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/config"
)

type acmeCase struct {
	m     *Manager
	store *alerts.Store
	res   *certificate.Resource
}

func newAcmeCase(t *testing.T, hotSwap, pointedAtAcme bool, restartFn func()) *acmeCase {
	t.Helper()
	dataDir := t.TempDir()
	cfgPath := filepath.Join(dataDir, "config.yaml")
	fullCfg := config.DefaultConfig()
	fullCfg.DataDir = dataDir
	if pointedAtAcme {
		fullCfg.Server.TLSCert = filepath.Join(dataDir, "tls", "acme", "dw.example.com", "fullchain.pem")
		fullCfg.Server.TLSKey = filepath.Join(dataDir, "tls", "acme", "dw.example.com", "privkey.pem")
	}
	if err := config.Save(fullCfg, cfgPath); err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	store, err := alerts.NewStore(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	alerts.SetGlobal(store)
	t.Cleanup(func() { alerts.SetGlobal(nil) })
	return &acmeCase{
		m: &Manager{
			cfg:       config.AcmeConfig{Domains: []string{"dw.example.com"}, Apply: config.AcmeApplyConfig{HotSwap: hotSwap}, Retry: config.AcmeRetryConfig{MaxConsecutiveFailures: 2}},
			dataDir:   dataDir,
			fullCfg:   fullCfg,
			cfgPath:   cfgPath,
			status:    map[string]*DomainStatus{"dw.example.com": {Domain: "dw.example.com"}},
			restartFn: restartFn,
		},
		store: store,
		res: &certificate.Resource{
			Certificate: selfSignedPEMForTest(t, key),
			PrivateKey:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
		},
	}
}

func requireAcmeAlerts(t *testing.T, c *acmeCase, want ...struct {
	code  string
	level alerts.Level
	args  []string
	title string
	body  string
}) {
	t.Helper()
	got := c.store.List()
	if len(got) != len(want) {
		t.Fatalf("alerts = %d, want %d", len(got), len(want))
	}
	events := c.m.IssuerLog()
	if len(events) != len(want) {
		t.Fatalf("issuer log = %d events, want %d", len(events), len(want))
	}
	for i, w := range want {
		a := got[len(got)-1-i]
		if a.Code != w.code || a.Level != w.level || !reflect.DeepEqual(a.Args, w.args) {
			t.Fatalf("alert %d = code %q level %q args %q, want code %q level %q args %q", i, a.Code, a.Level, a.Args, w.code, w.level, w.args)
		}
		title, body, ok := alerts.Render(a.Code, a.Args)
		if !ok || title != w.title || body != w.body {
			t.Fatalf("alert %d English = %q / %q, want %q / %q", i, title, body, w.title, w.body)
		}
		if ev := events[i]; ev.Message != w.title || ev.Detail != w.body || ev.Level != string(w.level) {
			t.Fatalf("issuer log %d = %+v, want the same text and level", i, ev)
		}
	}
}

type acmeAlert = struct {
	code  string
	level alerts.Level
	args  []string
	title string
	body  string
}

func acmeIssued(expires string) acmeAlert {
	return acmeAlert{"acme_certificate_issued", alerts.LevelInfo, []string{"dw.example.com", expires}, "ACME certificate issued: dw.example.com", "expires " + expires}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimeAcmeApplyAlertsCarryTheirCodeAndValues(t *testing.T) {
	for _, tc := range []struct {
		name          string
		hotSwap       bool
		pointedAtAcme bool
		restart       bool
		second        acmeAlert
	}{
		{"hot swap on an unchanged path", true, true, true, acmeAlert{"acme_certificate_hot_swapped", alerts.LevelInfo, []string{},
			"ACME certificate applied without a restart (hot_swap)", "the TLS listener reloads the cert from disk on its next handshake"}},
		{"hot swap on a changed path", true, false, true, acmeAlert{"acme_hot_swap_path_change", alerts.LevelInfo, []string{},
			"ACME hot_swap enabled, but this is a cert-path change", "a running listener can't hot-reload a path it isn't watching -- restarting once; subsequent renewals at this same path won't need to"}},
		{"no restart callback", false, false, false, acmeAlert{"acme_certificate_restart_needed", alerts.LevelWarn, []string{},
			"ACME certificate written, manual restart needed", "no restart callback was configured for this Manager"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var restart func()
			if tc.restart {
				restart = func() {}
			}
			c := newAcmeCase(t, tc.hotSwap, tc.pointedAtAcme, restart)
			if err := c.m.applyCertificate(c.res); err != nil {
				t.Fatal(err)
			}
			leaf, err := parseLeafCert(c.res.Certificate)
			if err != nil {
				t.Fatal(err)
			}
			requireAcmeAlerts(t, c, acmeIssued(leaf.NotAfter.Format(time.RFC3339)), tc.second)
		})
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimeAcmeOrderFailureAlertCarriesItsCodeAndLevel(t *testing.T) {
	c := newAcmeCase(t, false, false, nil)
	c.m.recordFailure("dw.example.com", errors.New("rate limited"))
	c.m.recordFailure("dw.example.com", errors.New("still rate limited"))
	requireAcmeAlerts(t, c,
		acmeAlert{"acme_order_failed", alerts.LevelWarn, []string{"dw.example.com", "rate limited"}, "ACME order failed: dw.example.com", "rate limited"},
		acmeAlert{"acme_order_failed", alerts.LevelError, []string{"dw.example.com", "still rate limited"}, "ACME order failed: dw.example.com", "still rate limited"})
}
