package main

import (
	"path/filepath"

	"github.com/dmz006/datawatch/internal/roles"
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
