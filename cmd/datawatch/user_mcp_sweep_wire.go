package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/channel"
)

var runningUnderTest = testing.Testing

func sweepStaleUserMCPEntry(dataDir string) bool {
	if runningUnderTest() {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil || filepath.Clean(expandHome(dataDir)) != filepath.Join(home, ".datawatch") {
		return false
	}
	removed, err := channel.RemoveStaleUserEntry(home)
	if err != nil {
		fmt.Println("[warn] could not remove the stale datawatch entry from the user-level MCP file")
	}
	if removed {
		fmt.Println("[channel] removed a stale datawatch entry from the user-level MCP file")
	}
	return removed
}
