package proxy

import (
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/settings"
)

const (
	keyEnabled                 = "proxy.enabled"
	keyHealthInterval          = "proxy.health_interval"
	keyRequestTimeout          = "proxy.request_timeout"
	keyOfflineQueueSize        = "proxy.offline_queue_size"
	keyCircuitBreakerThreshold = "proxy.circuit_breaker_threshold"
	keyCircuitBreakerReset     = "proxy.circuit_breaker_reset"
)

// DeclareSettings puts the proxy keys into the settings table. It is a call and not an init
// because the table's own tests link this package and expect only their own keys.
func DeclareSettings() { declareOnce() }

var declareOnce = sync.OnceFunc(func() {
	atLeast := 1.0
	count := settings.Type{Kind: settings.Int, Min: &atLeast}
	for _, s := range []settings.Setting{
		{Key: keyEnabled, Type: settings.Type{Kind: settings.Bool}, Default: false,
			Description: "Proxy aggregation mode. No reader today: the proxy starts when remote servers are configured.",
			Field:       func(c *config.Config) any { return &c.Proxy.Enabled }},
		{Key: keyHealthInterval, Type: count, Default: 30,
			Description: "Seconds between remote health checks",
			Field:       func(c *config.Config) any { return &c.Proxy.HealthInterval }},
		{Key: keyRequestTimeout, Type: count, Default: 10,
			Description: "Seconds per remote request",
			Field:       func(c *config.Config) any { return &c.Proxy.RequestTimeout }},
		{Key: keyOfflineQueueSize, Type: count, Default: 100,
			Description: "Max queued commands per server",
			Field:       func(c *config.Config) any { return &c.Proxy.OfflineQueueSize }},
		{Key: keyCircuitBreakerThreshold, Type: count, Default: 3,
			Description: "Failures before marking a server down",
			Field:       func(c *config.Config) any { return &c.Proxy.CircuitBreakerThreshold }},
		{Key: keyCircuitBreakerReset, Type: count, Default: 30,
			Description: "Seconds before retrying a downed server",
			Field:       func(c *config.Config) any { return &c.Proxy.CircuitBreakerReset }},
	} {
		s.Levels = []settings.Level{settings.LevelAll}
		if err := settings.Declare(s); err != nil {
			panic(err)
		}
	}
})

// PoolConfigFrom reads the pool settings and the offline queue size in force.
func PoolConfigFrom(cfg *config.Config) (PoolConfig, int) {
	DeclareSettings()
	seconds := func(key string) time.Duration { return time.Duration(number(cfg, key)) * time.Second }
	return PoolConfig{
		RequestTimeout:          seconds(keyRequestTimeout),
		CircuitBreakerThreshold: number(cfg, keyCircuitBreakerThreshold),
		CircuitBreakerReset:     seconds(keyCircuitBreakerReset),
		HealthInterval:          seconds(keyHealthInterval),
	}, number(cfg, keyOfflineQueueSize)
}

func number(cfg *config.Config, key string) int {
	// A negative number written into the file by hand has always meant the default.
	if r, err := settings.Resolve(cfg, nil, settings.Scope{}, key); err == nil && r.Value.(int) > 0 {
		return r.Value.(int)
	}
	s, _ := settings.Lookup(key)
	return s.Default.(int)
}
