package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

func writeReleaseRecordLine(t *testing.T, dir string) {
	t.Helper()
	line, err := json.Marshal(autonomouspkg.ReleaseRecord{Project: "demo", Tag: "v1.2.3", PushedCommit: "abc123def",
		PushedAt: time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC), PushOutcome: "pushed", CIOutcome: autonomouspkg.ReleaseCIGreen})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, autonomouspkg.ReleaseRecordFileName), append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Source: docs/howto/release-push-and-tag.md, "Status in this build": the release record store is installed at start and release_push_status shows the last recorded release
func TestReleaseRecordStoreInstall(t *testing.T) {
	cases := []struct {
		name       string
		dataDir    func(t *testing.T) string
		wantErr    bool
		wantCommit string
	}{
		{"a recorded release is read", func(t *testing.T) string {
			dir := t.TempDir()
			writeReleaseRecordLine(t, dir)
			return dir
		}, false, "abc123def"},
		{"an empty folder holds no release", func(t *testing.T) string { return t.TempDir() }, false, ""},
		{"an unreadable folder is reported once and holds no release", func(t *testing.T) string {
			file := filepath.Join(t.TempDir(), "not-a-folder")
			if err := os.WriteFile(file, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			return file
		}, true, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			autonomouspkg.SetReleaseRecordStore(nil)
			t.Cleanup(func() { autonomouspkg.SetReleaseRecordStore(nil) })
			var logged bytes.Buffer
			prev := log.Writer()
			log.SetOutput(&logged)
			t.Cleanup(func() { log.SetOutput(prev) })

			err := installReleaseRecordStore(c.dataDir(t))
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v, want error %v", err, c.wantErr)
			}
			wantLines := 0
			if c.wantErr {
				wantLines = 1
			}
			if got := strings.Count(logged.String(), "release record store"); got != wantLines {
				t.Errorf("logged %d times, want %d: %q", got, wantLines, logged.String())
			}
			rec := autonomouspkg.ReadLastRelease("demo")
			switch {
			case c.wantCommit == "" && rec != nil:
				t.Errorf("want no release, got %+v", rec)
			case c.wantCommit != "" && (rec == nil || rec.Tag != "v1.2.3" || rec.PushedCommit != c.wantCommit || rec.PushOutcome != "pushed"):
				t.Errorf("release = %+v", rec)
			}
		})
	}
}

// Source: docs/howto/release-push-and-tag.md, "Status in this build": the release record store is installed at start and release_push_status shows the last recorded release
func TestReleaseRecordStoreServesTheStartedDaemon(t *testing.T) {
	d := startStartupDaemonAs(t, startupVariant{shortMux: true, upLine: "datawatch v" + Version + " started.",
		seed: func(dataDir string) { writeReleaseRecordLine(t, dataDir) }}, "")
	defer d.stop()
	d.release()
	d.waitFor("the web server", d.healthy)
	resp, err := d.client().Post(d.baseURL+"/api/mcp/call", "application/json",
		strings.NewReader(`{"tool":"release_push_status","args":{"project":"demo"}}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "v1.2.3") || !strings.Contains(string(body), "abc123def") {
		t.Errorf("release_push_status answered %d: %s", resp.StatusCode, body)
	}
}
