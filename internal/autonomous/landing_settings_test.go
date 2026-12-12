package autonomous

import (
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/settings"
)

// Source: docs/howto/project-automation-policy.md, "Pull-request landing values".
func TestPullRequestSettingsResolveProjectOverDaemon(t *testing.T) {
	cfg := &config.Config{}
	read := func(project string) PullRequestSettings {
		t.Helper()
		got, err := PullRequestSettingsFor(cfg, project)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	start := PullRequestSettings{OpenCeiling: "ask_first", MaxOpen: 1, CheckPoll: 30 * time.Second, ReviewPoll: 30 * time.Minute}
	if got := read("core-api"); got != start {
		t.Errorf("start values = %+v, want %+v", got, start)
	}

	// The config write stores a table key at the daemon level through this call.
	for _, a := range settings.Apply(cfg, nil, settings.LevelAll, settings.Scope{}, map[string]any{
		"autonomous.pull_request.open_ceiling":        "record_only",
		"autonomous.pull_request.max_open":            float64(2),
		"autonomous.pull_request.check_poll_seconds":  float64(60),
		"autonomous.pull_request.review_poll_seconds": float64(600),
	}) {
		if !a.Stored {
			t.Fatalf("daemon write of %s refused: %s", a.Key, a.Reason)
		}
	}
	daemon := PullRequestSettings{OpenCeiling: "record_only", MaxOpen: 2, CheckPoll: time.Minute, ReviewPoll: 10 * time.Minute}

	if err := yaml.Unmarshal([]byte(`
core-api:
  dir: /srv/core-api
  policy:
    pull_request_open_ceiling: act
    pull_request_max_open: 3
    pull_request_check_poll_seconds: 15
    pull_request_review_poll_seconds: 3600
web:
  dir: /srv/web
  policy:
    pull_request_max_open: 4
`), &cfg.Projects); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]PullRequestSettings{
		// A higher ceiling than the daemon's holds: none of these is a limit a project may only tighten.
		"core-api":     {OpenCeiling: "act", MaxOpen: 3, CheckPoll: 15 * time.Second, ReviewPoll: time.Hour},
		"web":          {OpenCeiling: daemon.OpenCeiling, MaxOpen: 4, CheckPoll: daemon.CheckPoll, ReviewPoll: daemon.ReviewPoll},
		"unregistered": daemon,
		"":             daemon,
	} {
		if got := read(name); got != want {
			t.Errorf("project %q = %+v, want %+v", name, got, want)
		}
		if err := config.ValidateProjectPolicy(cfg.Projects[name].Policy, name+".policy"); err != nil {
			t.Errorf("project %q: %v", name, err)
		}
	}

	word, none := "sometimes", 0
	for key, bad := range map[string]*config.ProjectPolicy{
		"pull_request_open_ceiling":        {PullRequestOpenCeiling: &word},
		"pull_request_max_open":            {PullRequestMaxOpen: &none},
		"pull_request_check_poll_seconds":  {PullRequestCheckPollSeconds: &none},
		"pull_request_review_poll_seconds": {PullRequestReviewPollSeconds: &none},
	} {
		if err := config.ValidateProjectPolicy(bad, "web.policy"); err == nil || !strings.Contains(err.Error(), "web.policy."+key) {
			t.Errorf("bad %s: error = %v", key, err)
		}
	}

	// A bad value written into the file by hand is reported; a 0 number reads as unset.
	cfg.Autonomous.PullRequest.OpenCeiling = word
	if _, err := PullRequestSettingsFor(cfg, ""); err == nil || !strings.Contains(err.Error(), "autonomous.pull_request.open_ceiling") {
		t.Errorf("hand-written ceiling: error = %v", err)
	}
	cfg.Autonomous.PullRequest.OpenCeiling = "record_only"
	cfg.Autonomous.PullRequest.MaxOpen = -1
	if _, err := PullRequestSettingsFor(cfg, ""); err == nil || !strings.Contains(err.Error(), "autonomous.pull_request.max_open") {
		t.Errorf("hand-written number: error = %v", err)
	}

	for _, key := range []string{"open_ceiling", "max_open", "check_poll_seconds", "review_poll_seconds"} {
		s, ok := settings.Lookup("autonomous.pull_request." + key)
		if !ok || s.Control || !strings.Contains(s.Description, "start value is not approved") {
			t.Errorf("%s: declared=%v control=%v description=%q", key, ok, s.Control, s.Description)
		}
	}
}
