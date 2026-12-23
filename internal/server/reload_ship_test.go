package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
)

func saveShipConfig(t *testing.T, s *Server, ship config.AutonomousShipConfig) {
	t.Helper()
	cfg := *s.cfg
	cfg.Autonomous.Ship = ship
	if err := config.Save(&cfg, s.cfgPath); err != nil {
		t.Fatalf("save: %v", err)
	}
}

func installShipConfig(t *testing.T, ship config.AutonomousShipConfig) {
	t.Helper()
	autonomous.SetShipConfig(ship)
	t.Cleanup(func() { autonomous.SetShipConfig(config.AutonomousShipConfig{}) })
}

// Source: docs/howto/automata-checks-and-ship.md, "Change a mode": a reload applies the `autonomous.ship` settings to the running daemon.
func TestReloadShip_EveryReloadRouteAppliesTheShipSettings(t *testing.T) {
	routes := []struct {
		name   string
		reload func(t *testing.T, s *Server) ReloadResult
	}{
		{"reload", func(_ *testing.T, s *Server) ReloadResult { return s.reload() }},
		{"Reload", func(_ *testing.T, s *Server) ReloadResult { return s.Reload() }},
		{"POST /api/reload", func(t *testing.T, s *Server) ReloadResult {
			rr := httptest.NewRecorder()
			s.handleReload(rr, httptest.NewRequest(http.MethodPost, "/api/reload", nil))
			var res ReloadResult
			if err := json.NewDecoder(rr.Body).Decode(&res); err != nil {
				t.Fatalf("status=%d decode: %v", rr.Code, err)
			}
			return res
		}},
	}
	for _, route := range routes {
		t.Run(route.name, func(t *testing.T) {
			s := bl90Server(t)
			dir := t.TempDir()
			installShipConfig(t, config.AutonomousShipConfig{Tag: "on"})
			saveShipConfig(t, s, config.AutonomousShipConfig{Tag: "shadow"})

			res := route.reload(t, s)

			if !res.OK {
				t.Fatalf("reload failed: %+v", res)
			}
			if got := autonomous.ShipPolicyFor(dir).Tag; got != "shadow" {
				t.Errorf("tag mode after reload = %q, want shadow", got)
			}
			if !contains(res.Applied, "autonomous.ship") {
				t.Errorf("applied = %v, want autonomous.ship", res.Applied)
			}
		})
	}
}

// Source: docs/howto/automata-checks-and-ship.md, "Change a mode": a reload applies the `autonomous.ship` settings to the running daemon.
func TestReloadShip_UnchangedShipSectionAppliesNothing(t *testing.T) {
	s := bl90Server(t)
	dir := t.TempDir()
	saveShipConfig(t, s, config.AutonomousShipConfig{Tag: "shadow"})
	installShipConfig(t, config.AutonomousShipConfig{})
	if res := s.reload(); !res.OK {
		t.Fatalf("first reload failed: %+v", res)
	}
	autonomous.SetShipConfig(config.AutonomousShipConfig{Tag: "off"})

	res := s.reload()

	if !res.OK {
		t.Fatalf("second reload failed: %+v", res)
	}
	if got := autonomous.ShipPolicyFor(dir).Tag; got != "off" {
		t.Errorf("tag mode = %q: an unchanged ship section was applied again", got)
	}
	if contains(res.Applied, "autonomous.ship") {
		t.Errorf("applied = %v, want no autonomous.ship", res.Applied)
	}
}

// Source: docs/howto/automata-checks-and-ship.md, "Change a mode": a reload applies the `autonomous.ship` settings to the running daemon.
func TestReloadShip_ProjectOverrideTakesEffect(t *testing.T) {
	s := bl90Server(t)
	dir := t.TempDir()
	installShipConfig(t, config.AutonomousShipConfig{Tag: "on"})
	s.cfg.Autonomous.Ship = config.AutonomousShipConfig{Tag: "on"}
	saveShipConfig(t, s, config.AutonomousShipConfig{
		Tag:      "on",
		Projects: map[string]config.AutonomousShipOverride{dir: {Tag: "off"}},
	})

	res := s.reload()

	if !res.OK {
		t.Fatalf("reload failed: %+v", res)
	}
	if got := autonomous.ShipPolicyFor(dir).Tag; got != "off" {
		t.Errorf("project tag mode after reload = %q, want off", got)
	}
}
