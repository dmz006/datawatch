package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"context"

	"github.com/dmz006/datawatch/internal/acceptance"
	"github.com/dmz006/datawatch/internal/config"
)

func TestAcceptanceReviewerModelSettingTakesOnlySonnetOrHaiku(t *testing.T) {
	cfg := &config.Config{}
	set := func(v string) { applyConfigPatch(cfg, map[string]interface{}{"acceptance.reviewer_model": v}) }
	set("haiku")
	if cfg.Acceptance.ReviewerModel != "haiku" {
		t.Fatalf("%q", cfg.Acceptance.ReviewerModel)
	}
	for _, bad := range []string{"opus", "claude-opus-5-5", "qwen3:27b", "claude-fable-5-2"} {
		set(bad)
		if cfg.Acceptance.ReviewerModel != "haiku" {
			t.Fatalf("%q was stored", cfg.Acceptance.ReviewerModel)
		}
	}
	set("claude-sonnet-5-5")
	if cfg.Acceptance.ReviewerModel != "claude-sonnet-5-5" {
		t.Fatalf("%q", cfg.Acceptance.ReviewerModel)
	}
	set("")
	if cfg.Acceptance.ReviewerModel != "" {
		t.Fatalf("the reviewer could not be turned off: %q", cfg.Acceptance.ReviewerModel)
	}
}

type usableReviewer struct{}

func (usableReviewer) Settings() string                { return "stand-in" }
func (usableReviewer) Held() (string, time.Time, bool) { return "", time.Time{}, false }
func (usableReviewer) Review(context.Context, acceptance.ReviewRequest) (acceptance.ReviewReply, error) {
	return acceptance.ReviewReply{}, nil
}

func TestAcceptanceViewFlagsAMissingReviewerOnlyWhenThereIsNone(t *testing.T) {
	const create = `{"id":"r1","ask":"do it","items":[{"id":"j","statement":"it is done","from":"do it","method":"review"}]}`
	s, _ := acceptanceServer(t, "report")
	rr := acceptanceDo(s, http.MethodPost, "/api/acceptance/edit", create, nil)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"no_checker"`) {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
	svc, err := acceptance.Open(acceptance.Options{Path: t.TempDir() + "/a.json", Mode: func() string { return "report" }, Reviewer: usableReviewer{}})
	if err != nil {
		t.Fatal(err)
	}
	s.SetAcceptance(svc, false)
	rr = acceptanceDo(s, http.MethodPost, "/api/acceptance/edit", create, nil)
	if rr.Code != 200 || strings.Contains(rr.Body.String(), `"no_checker"`) {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
}
