package main

import (
	"log"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

func installReleaseRecordStore(dataDir string) error {
	st, err := autonomouspkg.NewReleaseRecordStore(dataDir)
	if err != nil {
		log.Printf("[warn] release record store: %v", err)
		return err
	}
	autonomouspkg.SetReleaseRecordStore(st)
	return nil
}
