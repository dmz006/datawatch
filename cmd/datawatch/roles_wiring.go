package main

import (
	"path/filepath"

	"github.com/dmz006/datawatch/internal/pause"
	"github.com/dmz006/datawatch/internal/roles"
	"github.com/dmz006/datawatch/internal/session"
)

var roleList *roles.List

func wireRoles(dataDir string, key []byte) (*roles.List, error) {
	l, err := roles.New(filepath.Join(dataDir, "roles.json"), key)
	if err != nil {
		return nil, err
	}
	roleList = l
	return l, nil
}

func wireRoleResolvers() {
	session.SetRoleBaseResolver(func(name string) string {
		if r, ok := roleList.Get(name); ok && r.Base != "" {
			return r.Base
		}
		return name
	})
	pause.SetRoleNames(func() []string {
		all := roleList.All()
		names := make([]string, 0, len(all))
		for _, r := range all {
			names = append(names, r.Name)
		}
		return names
	})
}
