package main

import (
	"bytes"
	"strings"
	"testing"
)

// Source: ledger-intent.tsv 10-F049 item 2, "total free slots and which node the next worker takes".
func TestCapacityText_CLIShowsPoolSummary(t *testing.T) {
	var out bytes.Buffer
	if err := renderCapacity(&out, []byte(`{"pool_summary":{"free_slots":3,"next_node":"big"}}`), false); err != nil {
		t.Fatal(err)
	}
	if want := "Free worker slots: 3; next worker node: big\n"; !strings.HasSuffix(out.String(), want) {
		t.Fatalf("missing %q:\n%s", want, out.String())
	}
}
