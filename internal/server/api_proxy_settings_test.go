package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/proxy"
	"github.com/dmz006/datawatch/internal/settings"
)

var proxyNumberKeys = []string{
	"proxy.circuit_breaker_reset", "proxy.circuit_breaker_threshold", "proxy.health_interval",
	"proxy.offline_queue_size", "proxy.request_timeout",
}

type proxyWriteReply struct {
	Status   string   `json:"status"`
	Error    string   `json:"error"`
	Applied  []string `json:"applied"`
	Restart  []string `json:"requires_restart"`
	Skipped  []string `json:"skipped"`
	Problems []string `json:"skipped_problems"`
	Unknown  []string `json:"unknown_keys"`
}

func putProxy(t *testing.T, s *Server, patch map[string]interface{}) (int, proxyWriteReply) {
	t.Helper()
	rr := putConfig(t, s, patch)
	var reply proxyWriteReply
	if err := json.Unmarshal(rr.Body.Bytes(), &reply); err != nil {
		t.Fatalf("reply %q: %v", rr.Body.String(), err)
	}
	return rr.Code, reply
}

func readProxyBlock(t *testing.T, s *Server) map[string]any {
	t.Helper()
	rr := httptest.NewRecorder()
	s.handleGetConfig(rr, httptest.NewRequest(http.MethodGet, "/api/config", nil))
	var read map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &read); err != nil {
		t.Fatal(err)
	}
	block, _ := read["proxy"].(map[string]any)
	return block
}

// Source: settings table design, task 11 test: a table-owned key is listed under applied or
// requires_restart exactly as before the move.
func TestProxyKeysInTheWriteReplyAsBefore(t *testing.T) {
	s := newConfigAuditTestServer(t)
	for _, key := range append([]string{"proxy.enabled"}, proxyNumberKeys...) {
		if _, ok := settings.Lookup(key); !ok {
			t.Errorf("%s is not in the settings table", key)
		}
	}

	code, reply := putProxy(t, s, map[string]interface{}{
		"proxy.enabled": true, "proxy.health_interval": 61, "proxy.request_timeout": 11,
		"proxy.offline_queue_size": 101, "proxy.circuit_breaker_threshold": 4, "proxy.circuit_breaker_reset": 31,
	})

	want := []string{
		"proxy.circuit_breaker_reset", "proxy.circuit_breaker_threshold", "proxy.enabled",
		"proxy.health_interval", "proxy.offline_queue_size", "proxy.request_timeout",
	}
	if code != http.StatusOK || !slices.Equal(reply.Applied, want) ||
		len(reply.Restart)+len(reply.Skipped)+len(reply.Unknown) != 0 {
		t.Errorf("status %d reply %+v, want 200 with all six applied", code, reply)
	}
	saved, err := config.Load(s.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := saved.Proxy, (config.ProxyConfig{Enabled: true, HealthInterval: 61, RequestTimeout: 11,
		OfflineQueueSize: 101, CircuitBreakerThreshold: 4, CircuitBreakerReset: 31}); got != want {
		t.Errorf("saved = %+v, want %+v", got, want)
	}
	block := readProxyBlock(t, s)
	for key, value := range map[string]any{"enabled": true, "health_interval": 61.0, "request_timeout": 11.0,
		"offline_queue_size": 101.0, "circuit_breaker_threshold": 4.0, "circuit_breaker_reset": 31.0} {
		if block[key] != value {
			t.Errorf("read proxy.%s = %v, want %v", key, block[key], value)
		}
	}
}

// Source: settings table design, later correction 8: a value that is not stored is named, status 400.
func TestZeroOrNegativeProxyNumberIsRefusedByName(t *testing.T) {
	for _, key := range proxyNumberKeys {
		for _, bad := range []int{0, -1} {
			s := newConfigAuditTestServer(t)
			s.cfg.Proxy = config.ProxyConfig{HealthInterval: 42, RequestTimeout: 42, OfflineQueueSize: 42,
				CircuitBreakerThreshold: 42, CircuitBreakerReset: 42}

			code, reply := putProxy(t, s, map[string]interface{}{key: bad, "server.port": 9090})

			if code != http.StatusBadRequest || !slices.Equal(reply.Skipped, []string{key}) ||
				!strings.Contains(reply.Error, key) || slices.Contains(reply.Applied, key) {
				t.Errorf("%s=%d: status %d reply %+v, want 400 naming the key", key, bad, code, reply)
			}
			if got := readProxyBlock(t, s)[strings.TrimPrefix(key, "proxy.")]; got != 42.0 {
				t.Errorf("%s=%d changed the value to %v", key, bad, got)
			}
			if s.cfg.Server.Port != 9090 {
				t.Errorf("%s=%d: the other key of the request was not stored", key, bad)
			}
		}
	}
}

// Source: settings table design, later correction 10(b): the Restart field agrees with reload's list.
func TestRestartFieldAgreesWithReload(t *testing.T) {
	s := newConfigAuditTestServer(t)
	if err := config.Save(s.cfg, s.cfgPath); err != nil {
		t.Fatal(err)
	}
	reload := s.reload()
	if !reload.OK {
		t.Fatalf("reload: %s", reload.Error)
	}
	checked := 0
	for _, st := range settings.All() {
		if strings.HasPrefix(st.Key, "settings_test.") {
			continue
		}
		listed := slices.ContainsFunc(reload.RequiresRestart, func(entry string) bool {
			if prefix, ok := strings.CutSuffix(entry, "*"); ok {
				return strings.HasPrefix(st.Key, prefix)
			}
			return entry == st.Key
		})
		if st.Restart != listed {
			t.Errorf("%s: Restart = %v, in reload's list = %v", st.Key, st.Restart, listed)
		}
		checked++
	}
	if checked < 6 {
		t.Errorf("checked %d table keys, want at least the six proxy keys", checked)
	}
}

// Source: docs/config-reference.yaml, Proxy Resilience: the file's values are read at start; 0 or below means the default.
func TestDaemonStartReadsTheProxyNumbers(t *testing.T) {
	pool, queue := proxy.PoolConfigFrom(&config.Config{Proxy: config.ProxyConfig{HealthInterval: 61,
		RequestTimeout: 11, OfflineQueueSize: 101, CircuitBreakerThreshold: 4, CircuitBreakerReset: 31}})
	want := proxy.PoolConfig{HealthInterval: 61 * time.Second, RequestTimeout: 11 * time.Second,
		CircuitBreakerThreshold: 4, CircuitBreakerReset: 31 * time.Second}
	if pool != want || queue != 101 {
		t.Fatalf("start values = %+v queue %d, want %+v queue 101", pool, queue, want)
	}
	pool, queue = proxy.PoolConfigFrom(&config.Config{Proxy: config.ProxyConfig{HealthInterval: -1,
		RequestTimeout: -1, OfflineQueueSize: -1, CircuitBreakerThreshold: -1, CircuitBreakerReset: -1}})
	defaults := proxy.PoolConfig{HealthInterval: 30 * time.Second, RequestTimeout: 10 * time.Second,
		CircuitBreakerThreshold: 3, CircuitBreakerReset: 30 * time.Second}
	if pool != defaults || queue != 100 {
		t.Fatalf("negative values = %+v queue %d, want the defaults", pool, queue)
	}
}
