//go:build linux

package proclimit

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/ownership"
)

// docs/operations.md "Ownership ledger": what datawatch creates is recorded with its owner and state.
func TestLimitedCommandFolderHasARow(t *testing.T) {
	l, err := ownership.Open(t.TempDir(), nil, ownership.Options{})
	if err != nil {
		t.Fatal(err)
	}
	old := ownership.Default()
	ownership.SetDefault(l)
	t.Cleanup(func() { ownership.SetDefault(old) })

	// A stand-in: the limit is only prepared here, so no command or scope is started.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "systemd-run"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("TMUX_TMPDIR", "")

	cmd := exec.Command("/bin/true")
	finish, err := Scope{MemoryBytes: 64 << 20}.Prepare(cmd, time.Minute)
	if err != nil {
		if strings.Contains(err.Error(), "already runs under the limit") {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	at := slices.Index(cmd.Args, "datawatch-scope")
	status, refuse := cmd.Args[at+1], cmd.Args[at+3]
	tmux := envValue(cmd.Env, "TMUX_TMPDIR")
	unit := ""
	for _, a := range cmd.Args {
		if u, ok := strings.CutPrefix(a, "--unit="); ok {
			unit = u
		}
	}

	rows := func() (out []string) {
		for _, r := range l.Under(levelCommand, unit) {
			out = append(out, string(r.Kind)+" "+r.Name+" "+string(r.State))
		}
		slices.Sort(out)
		return out
	}
	expect := func(state string) []string {
		out := []string{"folder " + status + " " + state, "folder " + refuse + " " + state,
			"folder " + tmux + " " + state, "process " + unit + ".scope " + state}
		slices.Sort(out)
		return out
	}
	if got := rows(); !slices.Equal(got, expect("alive")) {
		t.Errorf("rows of a prepared command = %q", got)
	}
	finish()
	if got := rows(); !slices.Equal(got, expect("removed")) {
		t.Errorf("rows after the command ended = %q", got)
	}
	for _, p := range []string{status, refuse, tmux} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", p, err)
		}
	}
}
