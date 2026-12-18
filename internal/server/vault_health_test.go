package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/secrets"
	"github.com/dmz006/datawatch/internal/server/multiserver"
)

type vaultHealthHarness struct {
	m      *VaultHealthMonitor
	st     secrets.VaultStatus
	active bool
	thr    int
	now    time.Time
	store  *alerts.Store
}

func newVaultHealthHarness(t *testing.T) *vaultHealthHarness {
	t.Helper()
	store, err := alerts.NewStore(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := &vaultHealthHarness{active: true, thr: 60, now: time.Unix(1000, 0), store: store,
		st: secrets.VaultStatus{Reachable: false, Address: "https://vault.example:8200", LastError: "connection refused"}}
	h.m = &VaultHealthMonitor{
		Status:           func() (secrets.VaultStatus, bool) { return h.st, h.active },
		ThresholdSeconds: func() int { return h.thr },
		Alerts:           store,
		Now:              func() time.Time { return h.now },
	}
	return h
}

func (h *vaultHealthHarness) advance(d time.Duration) { h.now = h.now.Add(d); h.m.Check() }
func (h *vaultHealthHarness) count() int              { return len(h.store.List()) }

func TestVaultHealthNoAlertUnderThreshold(t *testing.T) {
	h := newVaultHealthHarness(t)
	h.m.Check()
	h.advance(59 * time.Second)
	if h.count() != 0 {
		t.Fatalf("alerts = %d, want 0", h.count())
	}
	h.st.Reachable = true
	h.advance(time.Second)
	if h.count() != 0 {
		t.Fatalf("short failure raised alerts: %d", h.count())
	}
}

func TestVaultHealthSingleAlertNoRepeatRecoveryAndNewOutage(t *testing.T) {
	h := newVaultHealthHarness(t)
	h.m.Check()
	h.advance(60 * time.Second)
	if h.count() != 1 {
		t.Fatalf("alerts at threshold = %d, want 1", h.count())
	}
	a := h.store.List()[0]
	if a.Level != alerts.LevelError || !strings.Contains(alertBody(a), "https://vault.example:8200") || !strings.Contains(alertBody(a), "connection refused") {
		t.Fatalf("bad alert: %+v", a)
	}
	h.advance(10 * time.Minute)
	h.advance(10 * time.Minute)
	if h.count() != 1 {
		t.Fatalf("repeat during outage: %d", h.count())
	}
	h.st.Reachable = true
	h.advance(time.Second)
	if h.count() != 2 {
		t.Fatalf("recovery alert missing: %d", h.count())
	}
	h.advance(time.Minute)
	if h.count() != 2 {
		t.Fatalf("extra alert while healthy: %d", h.count())
	}
	h.st.Reachable = false
	h.m.Check()
	h.advance(60 * time.Second)
	if h.count() != 3 {
		t.Fatalf("new outage did not alert: %d", h.count())
	}
}

func TestVaultHealthDisabledAndNotVault(t *testing.T) {
	h := newVaultHealthHarness(t)
	h.thr = 0
	h.m.Check()
	h.advance(time.Hour)
	if h.count() != 0 {
		t.Fatalf("threshold 0 alerted: %d", h.count())
	}
	h.thr = 60
	h.active = false
	h.m.Check()
	h.advance(time.Hour)
	if h.count() != 0 {
		t.Fatalf("non-Vault backend alerted: %d", h.count())
	}
}

func TestVaultHealthAlertRedactsTokens(t *testing.T) {
	h := newVaultHealthHarness(t)
	h.st.LastError = `Get failed: X-Vault-Token: hvs.CAESIFAKEFAKEFAKETOKEN123456 token=s.abcdefghijklmnopqrstuv000 secret="supersecretvalue99"`
	h.m.Check()
	h.advance(60 * time.Second)
	if h.count() != 1 {
		t.Fatalf("alerts = %d", h.count())
	}
	a := h.store.List()[0]
	txt := alertTitle(a) + alertBody(a)
	for _, bad := range []string{"hvs.CAESIFAKE", "s.abcdefghijkl", "supersecretvalue99"} {
		if strings.Contains(txt, bad) {
			t.Fatalf("alert leaks %q: %s", bad, txt)
		}
	}
}

func TestVaultHealthStartStop(t *testing.T) {
	h := newVaultHealthHarness(t)
	h.m.Interval = time.Millisecond
	h.m.StartVaultHealthMonitor(t.Context())
	h.m.Stop()
	h.m.Stop()
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestVaultHealthAlertsCarryTheirCodesAndTheOldText(t *testing.T) {
	h := newVaultHealthHarness(t)
	h.m.Check()
	h.advance(60 * time.Second)
	h.st.Reachable = true
	h.advance(time.Second)
	got := h.store.List()
	if len(got) != 2 {
		t.Fatalf("alerts = %d, want 2", len(got))
	}
	wantNotice(t, got[1], "vault_unreachable", alerts.LevelError,
		[]string{"https://vault.example:8200", "60", "connection refused"},
		"Vault unreachable",
		"Vault at https://vault.example:8200 has been unreachable for 60 seconds or more.\nLast error: connection refused")
	wantNotice(t, got[0], "vault_recovered", alerts.LevelInfo,
		[]string{"https://vault.example:8200"},
		"Vault recovered", "Vault at https://vault.example:8200 is reachable again.")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestPeerHealthNoticesCarryTheirCodesAndTheOldText(t *testing.T) {
	peer := &multiserver.Entry{Name: "lab-2", URL: "https://lab-2:8443"}
	st, err := alerts.NewStore(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	st.AddSystemNotice(peerHealthNotice(peer, false, errors.New("dial tcp: refused")))
	st.AddSystemNotice(peerHealthNotice(peer, true, nil))
	got := st.List()
	if len(got) != 2 {
		t.Fatalf("alerts = %d, want 2", len(got))
	}
	wantNotice(t, got[1], "federation_peer_unreachable", alerts.LevelWarn,
		[]string{"lab-2", "https://lab-2:8443", "dial tcp: refused"},
		"Federation peer unreachable: lab-2",
		"Peer \"lab-2\" (https://lab-2:8443) failed health check: dial tcp: refused\n\nIf the peer's IP changed, update its URL with:\n  datawatch server update lab-2 --url <new-url>\n\nTip: use a Tailscale MagicDNS hostname to survive IP churn.")
	wantNotice(t, got[0], "federation_peer_recovered", alerts.LevelInfo,
		[]string{"lab-2", "https://lab-2:8443"},
		"Federation peer recovered: lab-2", "Peer \"lab-2\" (https://lab-2:8443) is reachable again.")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestPeerHealthLoopRaisesTheUnreachableAndRecoveredAlerts(t *testing.T) {
	var denied atomic.Bool
	var probes atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/sessions" {
			defer probes.Add(1)
			if denied.Load() {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(ts.Close)
	peers, err := multiserver.NewStore(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := peers.Add(&multiserver.Entry{Name: "lab-2", URL: ts.URL, Token: "tok", Enabled: true, Federated: true}); err != nil {
		t.Fatal(err)
	}
	st, err := alerts.NewStore(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	ticks := make(chan time.Time)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runPeerHealthLoop(ctx, peers, st, ticks)
	}()
	waitTrue(t, 3*time.Second, func() bool { return probes.Load() >= 1 })
	denied.Store(true)
	ticks <- time.Time{}
	waitAlerts(t, st, 1)
	denied.Store(false)
	ticks <- time.Time{}
	got := waitAlerts(t, st, 2)
	ticks <- time.Time{}
	ticks <- time.Time{}
	if n := len(st.List()); n != 2 {
		t.Errorf("an unchanged peer raised %d alerts in all, want 2", n)
	}
	cancel()
	<-done
	wantNotice(t, got[1], "federation_peer_unreachable", alerts.LevelWarn,
		[]string{"lab-2", ts.URL, "reachable (v) but authentication failed — check this server's token"},
		"Federation peer unreachable: lab-2",
		"Peer \"lab-2\" ("+ts.URL+") failed health check: reachable (v) but authentication failed — check this server's token\n\nIf the peer's IP changed, update its URL with:\n  datawatch server update lab-2 --url <new-url>\n\nTip: use a Tailscale MagicDNS hostname to survive IP churn.")
	wantNotice(t, got[0], "federation_peer_recovered", alerts.LevelInfo,
		[]string{"lab-2", ts.URL},
		"Federation peer recovered: lab-2", "Peer \"lab-2\" ("+ts.URL+") is reachable again.")
}
