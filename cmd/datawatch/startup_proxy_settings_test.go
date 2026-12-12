package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// Source: docs/config-reference.yaml, Proxy Resilience: health_interval is read at daemon start.
// Stand-ins: a fake remote server and the harness's claude scripts; two real daemons stay unverified.
func TestStartedDaemonChecksRemotesAtTheConfiguredInterval(t *testing.T) {
	var checks atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			checks.Add(1)
		}
	}))
	defer remote.Close()
	d := startStartupDaemonAs(t, startupVariant{extraYAML: "servers:\n  - name: peer\n    url: " + remote.URL +
		"\n    enabled: true\nproxy:\n  health_interval: 1\n"}, "")
	defer d.stop()
	d.release()
	d.waitFor("four health checks at the 1 s interval", func() bool { return checks.Load() >= 4 })
}
