package main

import (
	"github.com/dmz006/datawatch/internal/config"
	gitpkg "github.com/dmz006/datawatch/internal/git"
)

func gitHostsFromConfig(hosts []config.GitHostConfig) []gitpkg.GitHostConfig {
	out := make([]gitpkg.GitHostConfig, 0, len(hosts))
	for _, h := range hosts {
		out = append(out, gitpkg.GitHostConfig{
			Name: h.Name, Kind: h.Kind, BaseURL: h.BaseURL,
			CredentialSource: h.CredentialSource, VaultSecret: h.VaultSecret,
			SignTags: h.SignTags, SigningKey: h.SigningKey,
		})
	}
	return out
}
