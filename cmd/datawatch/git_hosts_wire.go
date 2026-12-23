package main

import (
	"github.com/dmz006/datawatch/internal/config"
	gitpkg "github.com/dmz006/datawatch/internal/git"
	"github.com/dmz006/datawatch/internal/server"
)

func gitHostsFromConfig(hosts []config.GitHostConfig) []gitpkg.GitHostConfig {
	out := make([]gitpkg.GitHostConfig, 0, len(hosts))
	for _, h := range hosts {
		out = append(out, server.ToGitHostCheckConfig(h))
	}
	return out
}
