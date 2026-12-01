package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/council"
	"github.com/dmz006/datawatch/internal/evals"
)

// Served through a real mux and listener, so the id arrives as it does in use.
func TestRunReadRoutesAnswerNotFoundForAnIDThatIsNotPlain(t *testing.T) {
	dir := t.TempDir()
	o := council.NewOrchestrator(dir)
	r := evals.NewRunner(dir)
	s := &Server{councilOrch: o, evalsRunner: r}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/council/runs/", s.handleCouncilRuns)
	mux.HandleFunc("/api/evals/runs/", s.handleEvalsRuns)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	get := func(path string) (int, string) {
		res, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close() //nolint:errcheck
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}

	for route, runsDir := range map[string]string{"/api/council/runs/": o.RunsDir(), "/api/evals/runs/": r.RunsDir()} {
		if err := os.MkdirAll(runsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{filepath.Join(runsDir, "..", "outside.json"), filepath.Join(runsDir, "saved.json")} {
			if err := os.WriteFile(p, []byte(`{"id":"x"}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if code, body := get(route + "saved"); code != http.StatusOK {
			t.Errorf("%s saved run: %d %q", route, code, body)
		}
		missingCode, missingBody := get(route + "missing")
		code, body := get(route + "..%2Foutside")
		if missingCode != http.StatusNotFound || code != missingCode || body != missingBody {
			t.Errorf("%s: got %d %q, want the missing-run answer %d %q", route, code, body, missingCode, missingBody)
		}
	}
}
