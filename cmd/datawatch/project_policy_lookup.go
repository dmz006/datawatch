package main

import (
	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
)

// effectivePolicyFn resolves an Automaton's policy; projectOf names the
// project it belongs to by the membership rule (Manager.EffectiveProjectOf).
func effectivePolicyFn(cfg *config.Config, projectOf func(*autonomouspkg.PRD) (string, string)) autonomouspkg.PolicyFn {
	return func(prd *autonomouspkg.PRD) config.EffectivePolicy {
		var auto config.AutomatonOverrides
		var project *config.ProjectPolicy
		if prd != nil {
			auto = prd.PolicyOverrides()
			if projectOf != nil {
				name, _ := projectOf(prd)
				project = cfg.Projects[name].Policy
			}
		}
		return config.ResolveProjectPolicy(config.DaemonPolicySource{
			Autonomous: cfg.Autonomous,
			BurnGuard:  cfg.Usage.BurnGuard,
		}, project, auto)
	}
}
