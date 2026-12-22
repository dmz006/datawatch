package main

import (
	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

func plannerLaunchTags(mgr *autonomouspkg.Manager, prdID string) launchTags {
	var prd *autonomouspkg.PRD
	if mgr != nil {
		prd, _ = mgr.Store().GetPRD(prdID)
	}
	return withSessionProfile(mgr, launchTagsForDecompose(prdID), "planner", prd, nil)
}
