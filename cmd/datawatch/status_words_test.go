package main

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// Words of docs/datawatch-definitions.md "Status detail": the command line prints the block's text on standard error and keeps standard output one JSON document.
func TestCLIShowsStatusDetail(t *testing.T) {
	const block = `"status_detail":{"code":"built_awaiting_proof","kind":"waiting","wording_key":"k","text":"Built, awaiting proof"}`
	cases := []struct {
		name   string
		newCmd func() *cobra.Command
		args   []string
		body   string
		want   string
	}{
		{"list", newAutonomousPRDListCmd, nil,
			`{"prds":[{"id":"a1","title":"Sample","status":"completed",` + block + `},{"id":"a2","title":"Old","status":"draft"}]}`,
			"Sample (a1): Built, awaiting proof"},
		{"get", newAutonomousPRDGetCmd, []string{"a1"},
			`{"id":"a1","title":"Sample","status":"completed",` + block + `}`,
			"status: Built, awaiting proof"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withCaptureServer(t, &captureDaemon{replyBody: tc.body})
			stdout, stderr := runCapturingStreams(t, tc.newCmd(), tc.args)
			assertSingleJSONValue(t, stdout)
			if !strings.Contains(stderr, tc.want) {
				t.Errorf("standard error lacks %q:\n%s", tc.want, stderr)
			}
			if tc.name == "list" && strings.Contains(stderr, "Old") {
				t.Errorf("a row with no block printed a status line:\n%s", stderr)
			}
		})
	}
	t.Run("a reply without a block prints no status line", func(t *testing.T) {
		withCaptureServer(t, &captureDaemon{replyBody: `{"id":"a1","title":"Sample","status":"completed"}`})
		stdout, stderr := runCapturingStreams(t, newAutonomousPRDGetCmd(), []string{"a1"})
		assertSingleJSONValue(t, stdout)
		if strings.Contains(stderr, "status:") {
			t.Errorf("a status line without a block:\n%s", stderr)
		}
	})
}
