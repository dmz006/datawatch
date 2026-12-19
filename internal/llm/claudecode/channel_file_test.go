package claudecode

import (
	"context"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/channel"
)

func channelFileFor(t *testing.T, tmuxSession, fullID string) string {
	t.Helper()
	channel.SetBinaryHint("/opt/datawatch-channel")
	t.Cleanup(func() { channel.SetBinaryHint("") })
	path, err := channel.WriteSessionChannelConfig(t.TempDir(), tmuxSession, fullID, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func launchLine(t *testing.T, resume bool, w WorkerProfileLaunch) string {
	t.Helper()
	argv := startFakeTmux(t, false)
	b := NewWithOptions("claude", false, true).(*Backend)
	var err error
	if resume {
		err = b.LaunchResumeWithProfile(context.Background(), w, "", "cs-host-abcd", t.TempDir(), "", "name")
	} else {
		err = b.LaunchWithProfile(context.Background(), w, "", "cs-host-abcd", t.TempDir(), "")
	}
	if err != nil {
		t.Fatal(err)
	}
	return recordedCmd(t, argv)
}

// Source: docs/datawatch-definitions.md, the claude-code channel entry: the own entry comes from
// its launch file, added to the user's servers, so the launch is not strict.
func TestNormalLaunchPassesTheSessionsChannelFileAndIsNotStrict(t *testing.T) {
	path := channelFileFor(t, "cs-host-abcd", "host-abcd")
	want := "--dangerously-load-development-channels server:datawatch-host-abcd --mcp-config '" + path + "' --add-dir"
	for _, resume := range []bool{false, true} {
		cmd := launchLine(t, resume, WorkerProfileLaunch{})
		if !strings.Contains(cmd, want) {
			t.Errorf("resume=%v: want %q in:\n%s", resume, want, cmd)
		}
		if strings.Contains(cmd, "--strict-mcp-config") {
			t.Errorf("resume=%v: a normal session must stay non-strict:\n%s", resume, cmd)
		}
		if strings.Count(cmd, "--mcp-config") != strings.Count(cmd, "--add-dir") {
			t.Errorf("resume=%v: the resume and its fallback must both carry the file:\n%s", resume, cmd)
		}
	}
}

// Source: docs/datawatch-definitions.md, the claude-code channel entry: with
// no channel file the launch line is the old one.
func TestLaunchWithoutAChannelFileIsTheOldLine(t *testing.T) {
	for _, resume := range []bool{false, true} {
		cmd := launchLine(t, resume, WorkerProfileLaunch{})
		if strings.Contains(cmd, "--mcp-config") {
			t.Errorf("resume=%v: no file, no flag:\n%s", resume, cmd)
		}
		if !strings.Contains(cmd, "--dangerously-load-development-channels server:datawatch-host-abcd --add-dir") {
			t.Errorf("resume=%v: the old line changed:\n%s", resume, cmd)
		}
	}
}

// Source: docs/howto/worker-session-profiles.md: a profiled launch keeps its
// own strict file and the entry named datawatch, whatever channel file exists.
func TestProfiledLaunchIgnoresTheChannelFile(t *testing.T) {
	path := channelFileFor(t, "cs-host-abcd", "host-abcd")
	prof := launchOf(t, "datawatch-tools")
	for _, resume := range []bool{false, true} {
		cmd := launchLine(t, resume, prof)
		if !strings.Contains(cmd, "--strict-mcp-config") || !strings.Contains(cmd, "server:datawatch ") {
			t.Errorf("resume=%v: the profiled line changed:\n%s", resume, cmd)
		}
		if strings.Contains(cmd, path) {
			t.Errorf("resume=%v: a strict launch must not carry the channel file:\n%s", resume, cmd)
		}
	}
}

// Source: docs/howto/worker-session-profiles.md (a profile that cannot be
// applied starts the session without one): that launch gets the channel file.
func TestProfileFallbackLaunchGetsTheChannelFile(t *testing.T) {
	path := channelFileFor(t, "cs-host-abcd", "host-abcd")
	d := lockedDir(t)
	t.Setenv("TMPDIR", d)
	argv := startFakeTmux(t, false)
	b := NewWithOptions("claude", false, true).(*Backend)
	reason, err := b.LaunchWithProfileFallback(context.Background(), launchOf(t, "full"), "", "cs-host-abcd", d, "")
	if err != nil {
		t.Fatal(err)
	}
	if reason == "" {
		t.Fatal("the profile was expected to fall back")
	}
	cmd := recordedCmd(t, argv)
	if !strings.Contains(cmd, "--mcp-config '"+path+"' --add-dir") || strings.Contains(cmd, "--strict-mcp-config") {
		t.Errorf("the fallback launch lacks the channel file or is strict:\n%s", cmd)
	}
}

// Source: docs/datawatch-definitions.md, the claude-code channel entry: with the channel off a launch names
// no channel server and passes no channel file, whatever file exists.
func TestLaunchWithTheChannelOffPassesNoChannelFile(t *testing.T) {
	channelFileFor(t, "cs-host-abcd", "host-abcd")
	argv := startFakeTmux(t, false)
	b := NewWithOptions("claude", false, false).(*Backend)
	if err := b.LaunchWithProfile(context.Background(), WorkerProfileLaunch{}, "", "cs-host-abcd", t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	if cmd := recordedCmd(t, argv); strings.Contains(cmd, "--mcp-config") {
		t.Errorf("a launch with the channel off carries a channel file:\n%s", cmd)
	}
}
