package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/dmz006/datawatch/internal/audit"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/settings"
)

// The table is process wide and has no removal, so the test keys are declared once.
var declareTableTestKeys = sync.OnceValue(func() error {
	one := 1.0
	count := settings.Type{Kind: settings.Int, Min: &one}
	top := []settings.Level{settings.LevelAll}
	for _, s := range []settings.Setting{
		{Key: "settings_test.live", Type: count, Default: 3, Levels: top,
			Field: func(c *config.Config) any { return &c.Proxy.HealthInterval }},
		{Key: "settings_test.at_start", Type: count, Default: 3, Levels: top, Restart: true,
			Field: func(c *config.Config) any { return &c.Proxy.RequestTimeout }},
		{Key: "settings_test.refused", Type: count, Default: 3, Levels: top,
			Field: func(c *config.Config) any { return &c.Proxy.OfflineQueueSize }},
		{Key: "settings_test.opaque", Type: settings.Type{Kind: settings.String}, Levels: top, Secret: true,
			Field: func(c *config.Config) any { return &c.Vision.APIKey }},
	} {
		if err := settings.Declare(s); err != nil {
			return err
		}
	}
	return nil
})

// Source: settings table design, task 11 and its later correction: one reply, a refused key is
// named with its reason, the others are stored, status 400.
func TestTableOwnedKeyAppearsInTheWriteReply(t *testing.T) {
	if err := declareTableTestKeys(); err != nil {
		t.Fatal(err)
	}
	s := newConfigAuditTestServer(t)
	s.cfg.Proxy.OfflineQueueSize = 42

	rr := putConfig(t, s, map[string]interface{}{
		"settings_test.live":     5,
		"settings_test.at_start": 7,
		"settings_test.refused":  0,
		"settings_test.opaque":   "s3cr3t-value",
		"server.port":            9090,
	})

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body %s", rr.Code, rr.Body.String())
	}
	var reply struct {
		Status   string   `json:"status"`
		Error    string   `json:"error"`
		Applied  []string `json:"applied"`
		Restart  []string `json:"requires_restart"`
		Skipped  []string `json:"skipped"`
		Reason   string   `json:"skipped_reason"`
		Problems []string `json:"skipped_problems"`
		Unknown  []string `json:"unknown_keys"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if want := []string{"settings_test.live", "settings_test.opaque"}; !slices.Equal(reply.Applied, want) {
		t.Errorf("applied = %v, want %v", reply.Applied, want)
	}
	if want := []string{"server.port", "settings_test.at_start"}; !slices.Equal(reply.Restart, want) {
		t.Errorf("requires_restart = %v, want %v", reply.Restart, want)
	}
	if want := []string{"settings_test.refused"}; !slices.Equal(reply.Skipped, want) || len(reply.Unknown) != 0 {
		t.Errorf("skipped = %v unknown = %v, want %v and none", reply.Skipped, reply.Unknown, want)
	}
	why := "settings_test.refused: 0 is below the minimum 1"
	if !slices.Equal(reply.Problems, []string{why}) || reply.Reason == "" || strings.Contains(reply.Reason, "rotate-token") {
		t.Errorf("skipped_reason = %q skipped_problems = %v, want %q", reply.Reason, reply.Problems, why)
	}
	if reply.Status != "error" || !strings.Contains(reply.Error, why) {
		t.Errorf("status = %q error = %q", reply.Status, reply.Error)
	}

	saved, err := config.Load(s.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Proxy.HealthInterval != 5 || saved.Proxy.RequestTimeout != 7 || saved.Server.Port != 9090 ||
		saved.Vision.APIKey != "s3cr3t-value" {
		t.Errorf("saved = %d %d %d %q", saved.Proxy.HealthInterval, saved.Proxy.RequestTimeout,
			saved.Server.Port, saved.Vision.APIKey)
	}
	if saved.Proxy.OfflineQueueSize != 42 {
		t.Errorf("refused key changed the value to %d", saved.Proxy.OfflineQueueSize)
	}

	entries, err := s.auditLog.Read(audit.QueryFilter{Action: "configure"})
	if err != nil || len(entries) != 1 {
		t.Fatalf("audit entries = %d, %v", len(entries), err)
	}
	record, _ := json.Marshal(entries[0].Details)
	if strings.Contains(string(record), "s3cr3t-value") || strings.Contains(string(record), "settings_test.refused") ||
		!strings.Contains(string(record), "settings_test.live") {
		t.Errorf("audit record = %s", record)
	}

	get := httptest.NewRecorder()
	s.handleGetConfig(get, httptest.NewRequest(http.MethodGet, "/api/config", nil))
	var read map[string]any
	if err := json.Unmarshal(get.Body.Bytes(), &read); err != nil {
		t.Fatal(err)
	}
	block, _ := read["settings_test"].(map[string]any)
	if block["live"] != 5.0 || block["at_start"] != 7.0 || block["refused"] != 42.0 || block["opaque"] != "***" {
		t.Errorf("read back = %v", block)
	}
}

// Source: settings table card B3-49, step 5: the read adds the table's keys to what is there.
func TestTableKeyKeepsTheFieldsOfAStructBlock(t *testing.T) {
	out := map[string]interface{}{"block": struct {
		Kept int `json:"kept"`
	}{7}}
	configBlock(out, "block")["added"] = 1
	got, _ := out["block"].(map[string]interface{})
	if got["kept"] != 7.0 || got["added"] != 1 {
		t.Errorf("block = %v", out["block"])
	}
}
