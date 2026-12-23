package main

import (
	"reflect"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	gitpkg "github.com/dmz006/datawatch/internal/git"
)

// Source: docs/howto/git-hosts.md, "What the daemon does on each host kind": A tag created against a host entry that has `sign_tags: true` is always signed, the key comes from `signing_key` when set
func TestGitHostsFromConfig(t *testing.T) {
	full := config.GitHostConfig{
		Name: "work", Kind: "gitea", BaseURL: "https://git.example.com",
		CredentialSource: "vault", VaultSecret: "gitea-token",
		SignTags: true, SigningKey: "ABCD1234",
	}
	cases := []struct {
		name string
		in   []config.GitHostConfig
		want []gitpkg.GitHostConfig
	}{
		{"sign_tags and signing key", []config.GitHostConfig{full}, []gitpkg.GitHostConfig{{
			Name: "work", Kind: "gitea", BaseURL: "https://git.example.com",
			CredentialSource: "vault", VaultSecret: "gitea-token",
			SignTags: true, SigningKey: "ABCD1234",
		}}},
		{"signing off and no key", []config.GitHostConfig{{Name: "hub", Kind: "github"}},
			[]gitpkg.GitHostConfig{{Name: "hub", Kind: "github"}}},
		{"order kept", []config.GitHostConfig{{Name: "b"}, {Name: "a"}},
			[]gitpkg.GitHostConfig{{Name: "b"}, {Name: "a"}}},
		{"empty list", nil, []gitpkg.GitHostConfig{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := gitHostsFromConfig(tc.in); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("gitHostsFromConfig = %+v, want %+v", got, tc.want)
			}
		})
	}
}
