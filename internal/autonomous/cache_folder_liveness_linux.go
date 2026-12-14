//go:build linux

// An unreadable /proc reports unknown, which callers treat as held.

package autonomous

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func cacheFolderLiveness(path string) (held, known bool) {
	procRoot, err := os.ReadDir("/proc")
	if err != nil {
		return false, false // no readable /proc: liveness unknown → keep
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return false, false
	}
	inside := func(p string) bool {
		if !filepath.IsAbs(p) {
			return false
		}
		return p == abs || strings.HasPrefix(p, abs+string(filepath.Separator))
	}

	foundAny := false
	for _, e := range procRoot {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue // not a pid directory
		}
		pid := e.Name()
		foundAny = true
		if cwd, err := os.Readlink("/proc/" + pid + "/cwd"); err == nil && inside(cwd) {
			return true, true // a live process works inside the candidate
		}
		fds, err := os.ReadDir("/proc/" + pid + "/fd")
		if err != nil {
			continue // the process ended before we read its fds: not a holder
		}
		for _, fd := range fds {
			target, err := os.Readlink("/proc/" + pid + "/fd/" + fd.Name())
			if err != nil {
				continue
			}
			if inside(target) {
				return true, true // an open handle inside the candidate
			}
		}
	}
	if !foundAny {
		// /proc listed but held no pid entries: this is not a usable
		// liveness view — report unknown and let the sweep keep the
		// folder rather than claim no process holds it.
		return false, false
	}
	return false, true // every live pid checked: nothing holds the folder
}
