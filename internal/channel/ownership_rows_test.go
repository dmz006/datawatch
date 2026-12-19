//go:build !windows

package channel

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/ownership"
)

func testLedger(t *testing.T) *ownership.Ledger {
	t.Helper()
	l, err := ownership.Open(t.TempDir(), nil, ownership.Options{})
	if err != nil {
		t.Fatal(err)
	}
	old := ownership.Default()
	ownership.SetDefault(l)
	t.Cleanup(func() { ownership.SetDefault(old) })
	return l
}

func rowStates(l *ownership.Ledger, sessionID string) []ownership.State {
	var out []ownership.State
	for _, r := range l.Under(ownership.LevelSession, sessionID) {
		out = append(out, r.State)
	}
	return out
}

func register(t *testing.T, sessionID string) {
	t.Helper()
	if err := RegisterSessionMCP(sessionID, "", nil); err != nil {
		t.Fatal(err)
	}
}

// docs/operations.md "Ownership ledger": one entry for each thing datawatch creates, with its owner and state.
func TestEachRegistrationHasOneRow(t *testing.T) {
	f, l := newFakeClaude(t), testLedger(t)
	SetRegistrationRecord(t.TempDir())

	register(t, "host-ab12")
	register(t, "host-ab12")
	rows := l.Under(ownership.LevelSession, "host-ab12")
	if len(rows) != 1 {
		t.Fatalf("rows after two registrations of one name = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.Kind != ownership.KindMCPRegistration || r.Name != "datawatch-host-ab12" ||
		r.State != ownership.StateAlive || r.EndsWhen.Rule != ownership.EndsWithOwner {
		t.Fatalf("row = %+v", r)
	}

	UnregisterSessionMCP("host-ab12")
	if got := rowStates(l, "host-ab12"); len(got) != 1 || got[0] != ownership.StateRemoved {
		t.Fatalf("states after removal = %v, want [removed]", got)
	}

	// A folder where the entry goes makes the stand-in's add fail.
	if err := os.Mkdir(f.path(filepath.Join("entries", "datawatch-host-ff00")), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := RegisterSessionMCP("host-ff00", "", nil); err == nil {
		t.Fatal("the add was meant to fail")
	}
	if got := rowStates(l, "host-ff00"); len(got) != 1 || got[0] != ownership.StateRemoved {
		t.Fatalf("states after a failed add = %v, want [removed]", got)
	}

	register(t, "host-cd34")
	if err := os.Remove(f.path(filepath.Join("entries", "datawatch-host-cd34"))); err != nil {
		t.Fatal(err)
	}
	UnregisterSessionMCP("host-cd34")
	if got := rowStates(l, "host-cd34"); len(got) != 1 || got[0] != ownership.StateAlive {
		t.Fatalf("states after a removal claude refused = %v, want [alive]", got)
	}
}

// docs/operations.md "Ownership ledger": nothing is removed because of the ledger.
func TestStaleCleanupRemovesTheSameNamesAsBefore(t *testing.T) {
	f, l := newFakeClaude(t), testLedger(t)
	other, data := t.TempDir(), t.TempDir()

	SetRegistrationRecord(other)
	register(t, "host-else")
	SetRegistrationRecord(data)
	register(t, "host-dead")
	register(t, "host-live")
	f.entry("datawatch-host-none", "/opt/datawatch-channel")
	SetRegistrationRecord(data) // the daemon's next start

	finished(t, "the cleanup", startCleanup(true, func(id string) bool { return id == "host-live" }))

	for name, want := range map[string]bool{
		"datawatch-host-dead": false,
		"datawatch-host-live": true,
		"datawatch-host-else": true,
		"datawatch-host-none": true,
	} {
		if f.has(name) != want {
			t.Errorf("%s present = %v, want %v", name, f.has(name), want)
		}
	}
	for id, want := range map[string]ownership.State{
		"host-dead": ownership.StateRemoved,
		"host-live": ownership.StateAlive,
		"host-else": ownership.StateAlive,
	} {
		if got := rowStates(l, id); len(got) != 1 || got[0] != want {
			t.Errorf("rows of %s = %v, want [%s]", id, got, want)
		}
	}
	if got := rowStates(l, "host-none"); len(got) != 0 {
		t.Errorf("an entry datawatch did not make got rows: %v", got)
	}
}
