package autonomous

import (
	"fmt"
	"slices"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/settings"
)

const (
	keyPullRequestOpenCeiling       = "autonomous.pull_request.open_ceiling"
	keyPullRequestMaxOpen           = "autonomous.pull_request.max_open"
	keyPullRequestCheckPollSeconds  = "autonomous.pull_request.check_poll_seconds"
	keyPullRequestReviewPollSeconds = "autonomous.pull_request.review_poll_seconds"
)

// Declared as the package loads, so the config write and read own the keys from the first request.
func init() {
	atLeast := 1.0
	count := settings.Type{Kind: settings.Int, Min: &atLeast}
	for _, s := range []settings.Setting{
		{Key: keyPullRequestOpenCeiling, Type: settings.Type{Kind: settings.Enum, Values: config.PullRequestCeilings}, Default: "ask_first",
			Description: "Highest level at which datawatch may open a pull request; the start value is not approved",
			Field:       func(c *config.Config) any { return &c.Autonomous.PullRequest.OpenCeiling }},
		{Key: keyPullRequestMaxOpen, Type: count, Default: 1,
			Description: "Landing queue entries of one project that may wait for checks or review at once; the start value is not approved",
			Field:       func(c *config.Config) any { return &c.Autonomous.PullRequest.MaxOpen }},
		{Key: keyPullRequestCheckPollSeconds, Type: count, Default: 30,
			Description: "Seconds between reads of the repository host while a check runs; the start value is not approved",
			Field:       func(c *config.Config) any { return &c.Autonomous.PullRequest.CheckPollSeconds }},
		{Key: keyPullRequestReviewPollSeconds, Type: count, Default: 30 * 60,
			Description: "Seconds between reads of the repository host while a review is awaited; the start value is not approved",
			Field:       func(c *config.Config) any { return &c.Autonomous.PullRequest.ReviewPollSeconds }},
	} {
		s.Levels = []settings.Level{settings.LevelAll, settings.LevelProject}
		if err := settings.Declare(s); err != nil {
			panic(err)
		}
	}
}

// projectPolicyLevel is the table's project level: the project's own policy block, so there is no second store.
type projectPolicyLevel map[string]config.ProjectConfigEntry

func (p projectPolicyLevel) Get(level settings.Level, id, key string) (any, bool, error) {
	policy := p[id].Policy
	if level != settings.LevelProject || policy == nil {
		return nil, false, nil
	}
	switch key {
	case keyPullRequestOpenCeiling:
		if v := policy.PullRequestOpenCeiling; v != nil {
			return *v, true, nil
		}
	case keyPullRequestMaxOpen:
		if v := policy.PullRequestMaxOpen; v != nil {
			return *v, true, nil
		}
	case keyPullRequestCheckPollSeconds:
		if v := policy.PullRequestCheckPollSeconds; v != nil {
			return *v, true, nil
		}
	case keyPullRequestReviewPollSeconds:
		if v := policy.PullRequestReviewPollSeconds; v != nil {
			return *v, true, nil
		}
	}
	return nil, false, nil
}

func (p projectPolicyLevel) Set(_ settings.Level, id, key string, _ any) error {
	return fmt.Errorf("%s: set it in the policy block of project %q", key, id)
}

// PullRequestSettings are the pull-request landing values in force for one project.
type PullRequestSettings struct {
	OpenCeiling string
	MaxOpen     int
	CheckPoll   time.Duration
	ReviewPoll  time.Duration
}

// PullRequestSettingsFor reads them for a registered project; any other name gets the daemon values.
func PullRequestSettingsFor(cfg *config.Config, project string) (PullRequestSettings, error) {
	var first error
	read := func(key string) any {
		r, err := settings.Resolve(cfg, projectPolicyLevel(cfg.Projects), settings.Scope{Project: project}, key)
		if err != nil && first == nil {
			first = err
		}
		return r.Value
	}
	// The table checks writes and project values, not a daemon value written into the file by hand.
	count := func(key string) int {
		n, _ := read(key).(int)
		if n < 1 && first == nil {
			first = fmt.Errorf("%s: %d is invalid; use 1 or more", key, n)
		}
		return n
	}
	ceiling, _ := read(keyPullRequestOpenCeiling).(string)
	if !slices.Contains(config.PullRequestCeilings, ceiling) && first == nil {
		first = fmt.Errorf("%s: %q is not one of %v", keyPullRequestOpenCeiling, ceiling, config.PullRequestCeilings)
	}
	out := PullRequestSettings{
		OpenCeiling: ceiling,
		MaxOpen:     count(keyPullRequestMaxOpen),
		CheckPoll:   time.Duration(count(keyPullRequestCheckPollSeconds)) * time.Second,
		ReviewPoll:  time.Duration(count(keyPullRequestReviewPollSeconds)) * time.Second,
	}
	if first != nil {
		return PullRequestSettings{}, first
	}
	return out, nil
}
