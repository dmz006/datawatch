package channel

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/ownership"
)

// Source: docs/operations.md "Ownership ledger": a row that cannot be marked never made is printed, and the registration goes on.
func TestCloseRowsAfterFailedAddPrintsRowThatWasNotAlive(t *testing.T) {
	l, err := ownership.Open(t.TempDir(), nil, ownership.Options{Machine: "host"})
	if err != nil {
		t.Fatal(err)
	}
	ownership.SetDefault(l)
	t.Cleanup(func() { ownership.SetDefault(nil) })
	const name = "datawatch-ledger-x1"
	row, err := l.Register(ownership.Row{
		Kind: ownership.KindMCPRegistration, Name: name,
		Owner:     ownership.Ref{Level: ownership.LevelSession, ID: "ledger-x1"},
		EndsWhen:  ownership.EndsWhen{Rule: ownership.EndsWithOwner},
		CreatedBy: ownership.Creator{Place: "channel.claimRegistration"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.End(row.ID); err != nil {
		t.Fatal(err)
	}

	out := captureStdout(t, func() { closeRowsAfterFailedAdd(name, row.ID, false) })

	if !strings.Contains(out, "[channel] ownership ledger:") {
		t.Fatalf("stdout = %q, want the refused never-made line", out)
	}
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()
	fn()
	os.Stdout = old
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
