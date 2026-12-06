package main

import (
	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
)

func effectivePolicyFn(cfg *config.Config) autonomouspkg.PolicyFn {
	return func(prd *autonomouspkg.PRD) config.EffectivePolicy {
		var auto config.AutomatonOverrides
		if prd != nil {
			auto = prd.PolicyOverrides()
		}
		return config.ResolveProjectPolicy(config.DaemonPolicySource{
			Autonomous: cfg.Autonomous,
			BurnGuard:  cfg.Usage.BurnGuard,
		}, autonomouspkg.ProjectPolicyFor(cfg.Projects, prd), auto)
	}
}
