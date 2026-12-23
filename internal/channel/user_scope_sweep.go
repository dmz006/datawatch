package channel

import "path/filepath"

func RemoveStaleUserEntry(home string) (removed bool, err error) {
	path := filepath.Join(home, ".mcp.json")
	if stale, _, serr := IsStaleProjectMCPConfig(path); serr != nil || !stale {
		return false, nil
	}
	if _, rerr := readMCPFile(path); rerr != nil {
		return false, nil
	}
	if err := removeEntry(path, ProjectMCPEntryName, false); err != nil {
		return false, err
	}
	return true, nil
}
