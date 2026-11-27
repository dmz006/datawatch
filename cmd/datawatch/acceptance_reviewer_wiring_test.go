package main

import (
	"context"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/acceptance"
	"github.com/dmz006/datawatch/internal/config"
)

type noRunBackend struct{}

func (noRunBackend) Held() (string, time.Time, bool) { return "", time.Time{}, false }
func (noRunBackend) Run(context.Context, acceptance.ModelRequest) (acceptance.ModelAnswer, error) {
	return acceptance.ModelAnswer{}, nil
}

// The daemon plugs no reviewer in yet, and the plug-in point follows the live
// setting once something is.
func TestAcceptanceReviewerPlugInPoint(t *testing.T) {
	cfg := &config.Config{}
	cfg.Acceptance.ReviewerModel = "sonnet"
	if acceptanceReviewBackend != nil {
		t.Fatal("a reviewer backend is wired; nothing may start reviewer runs yet")
	}
	if r := acceptanceReviewer(cfg, nil); r != nil {
		t.Fatalf("a reviewer with no backend: %#v", r)
	}
	r := acceptanceReviewer(cfg, noRunBackend{})
	var a acceptance.Availability = r
	if r == nil || a.Unavailable() != "" {
		t.Fatalf("%#v", r)
	}
	cfg.Acceptance.ReviewerModel = "claude-opus-5-5"
	if a.Unavailable() == "" {
		t.Fatal("Opus was taken as a reviewer")
	}
}
