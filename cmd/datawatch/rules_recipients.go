package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/reqsource"
	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/supervisorloop"
)

// rulesDir sits beside the request store so the store's repair never sees it.
const rulesDir = "delivery-rules"

type rulesTextSource interface {
	DefaultPack() (string, error)
	ProjectPack(project string) (string, bool, error)
	ProjectRulesFile(project string) (string, bool, error)
}

var rulesInputRoles = []string{supervisorloop.LaunchRoleSupervisor}

// rulesInputsFor is one input per rule source that exists today. project is a
// registered project name; "" reads the embedded default pack only.
func rulesInputsFor(src rulesTextSource, project string) []delivery.RuleInput {
	item := func(id, text string) []delivery.RuleItem {
		return []delivery.RuleItem{{ID: id, Roles: rulesInputRoles, Text: text}}
	}
	one := func(id string, read func() (string, bool, error)) delivery.RuleInput {
		return delivery.RuleInput{ID: id, Read: func(context.Context) ([]delivery.RuleItem, error) {
			text, ok, err := read()
			if err != nil || !ok {
				return nil, err
			}
			return item(id, text), nil
		}}
	}
	inputs := []delivery.RuleInput{one("pack-default", func() (string, bool, error) {
		text, err := src.DefaultPack()
		return text, err == nil, err
	})}
	if project == "" {
		return inputs
	}
	return append(inputs,
		one("pack-project", func() (string, bool, error) { return src.ProjectPack(project) }),
		one("rules-file", func() (string, bool, error) { return src.ProjectRulesFile(project) }))
}

func rulesUncoveredFor(role string) []string {
	for _, r := range rulesInputRoles {
		if r == role {
			return nil
		}
	}
	return []string{role}
}

func rulesProjectName(cfg *config.Config, dir string) string {
	if cfg == nil || dir == "" {
		return ""
	}
	names := make([]string, 0, len(cfg.Projects))
	for name := range cfg.Projects {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if filepath.Clean(expandHome(cfg.Projects[name].Dir)) == filepath.Clean(dir) {
			return name
		}
	}
	return ""
}

func rulesBundleOf(ctx context.Context, src rulesTextSource, cfg *config.Config, role, dir string) (delivery.RulesBundle, error) {
	role = session.BaseRole(role)
	inputs := rulesInputsFor(src, rulesProjectName(cfg, dir))
	return delivery.BuildRulesBundle(ctx, inputs, rulesUncoveredFor(role), role, dir)
}

type rulesRecipients struct {
	list     func() []*session.Session
	requests delivery.RulesRequests
	src      rulesTextSource
	cfg      *config.Config
}

var _ delivery.RulesRecipients = rulesRecipients{}

func (r rulesRecipients) Recipients(ctx context.Context) ([]delivery.RulesRecipient, error) {
	all, err := r.requests.List(ctx, delivery.Caller{Kind: delivery.CallerDatawatch, Surface: delivery.SurfaceDaemon}, delivery.RequestFilter{})
	if err != nil {
		return nil, err
	}
	var out []delivery.RulesRecipient
	for _, s := range r.list() {
		// A role with no rule has nothing to deliver; an empty request would only use the per-pass limit.
		if s.LaunchRole == "" || !sessionLive(s.State) || rulesUncoveredFor(session.BaseRole(s.LaunchRole)) != nil {
			continue
		}
		given, givenAt, err := rulesGiven(s.FullID, all)
		if err != nil {
			return nil, err
		}
		project := rulesProjectName(r.cfg, s.ProjectDir)
		out = append(out, delivery.RulesRecipient{
			SessionID: s.FullID, Role: session.BaseRole(s.LaunchRole), Project: s.ProjectDir, Started: s.CreatedAt,
			Given: given, GivenAt: givenAt,
			Inputs: rulesInputsFor(r.src, project),
		})
	}
	return out, nil
}

func rulesGiven(sessionID string, all []delivery.RequestView) (string, time.Time, error) {
	version, change, err := delivery.NewestRulesVersion(sessionID, all)
	if err != nil || change == 0 {
		return "", time.Time{}, err
	}
	var at time.Time
	for _, v := range all {
		if v.Kind != delivery.ReqRules || v.Scope != (delivery.Scope{Kind: delivery.ScopeSession, ID: sessionID}) {
			continue
		}
		if _, c, ok := delivery.RulesRequestVersion(v.Request); ok && c == change && v.Created.After(at) {
			at = v.Created
		}
	}
	return version, at, nil
}

type rulesStartFile struct{ dir string }

var _ delivery.RulesStartStore = rulesStartFile{}

func (f rulesStartFile) files() reqsource.StartMarkFiles {
	return reqsource.StartMarkFiles{Dir: f.dir, Mark: "rules_start_mark.json", Enabled: "rules_enabled"}
}

func (f rulesStartFile) EnabledBefore() (bool, error) { return f.files().EnabledBefore() }

func (f rulesStartFile) Load() (delivery.RulesStartMark, bool, error) {
	var m delivery.RulesStartMark
	found, err := f.files().Load(&m)
	if err != nil || !found {
		return delivery.RulesStartMark{}, false, err
	}
	if m.Versions == nil {
		return delivery.RulesStartMark{}, false, fmt.Errorf("rules: start mark has no versions")
	}
	return m, true, nil
}

func (f rulesStartFile) Save(m delivery.RulesStartMark) error { return f.files().Save(m) }

// docs/howto/requests.md prints the key made from this id; renaming it breaks that command.
const rulesAlarmID = "requests_rules_over_limit"

// rulesAlarm raises one operator alert when a pass has more new requests than
// it may make, and stays open until the operator acknowledges it.
type rulesAlarm struct {
	mu       sync.Mutex
	unlisted bool
	list     *delivery.Engine
	alert    func(n alertspkg.Notice)
}

var _ delivery.RulesAlarm = (*rulesAlarm)(nil)

func (a *rulesAlarm) Open() (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.list == nil {
		return a.unlisted, nil
	}
	rep := a.list.Report()
	for _, en := range rep.Items {
		if en.Kind == delivery.KindAlarm && en.ID == rulesAlarmID {
			a.unlisted = false
			return true, nil
		}
	}
	// While the list cannot save, it holds the alarm without showing it.
	a.unlisted = a.unlisted && slices.Contains(rep.Red, delivery.RedCannotRecord)
	return a.unlisted, nil
}

func (a *rulesAlarm) Raise(waiting int) error {
	var err error
	if a.list != nil {
		err = a.list.Record(delivery.Candidate{Kind: delivery.KindAlarm, ID: rulesAlarmID, State: "raised",
			Problem: "acknowledge_alarm", Invariant: delivery.InvOverdue, Since: time.Now(), Sticky: true,
			WaitsOn: delivery.WaitsOnOperator})
	}
	a.mu.Lock()
	a.unlisted = a.list == nil || err != nil
	a.mu.Unlock()
	if a.alert != nil {
		a.alert(alertspkg.ExternalNotice(alertspkg.LevelError, "Rules changed for many sessions", fmt.Sprintf("%d sessions still wait for a rules request.", waiting)))
	}
	return err
}
