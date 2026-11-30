// A refused update of a model entry changes nothing: not the stored entry, and
// not the file it is saved to.
package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/inference"
)

// storedJSON is one entry as the registry holds it, every field included.
func storedJSON(t *testing.T, reg *inference.Registry, name string) string {
	t.Helper()
	l, err := reg.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLLMRefusedUpdateChangesNothing(t *testing.T) {
	const entry = `{"name":"u","kind":"ollama","uses":["helper","check"],"roles":["planning"],
		"tags":["a","b"],"auto_tags":["x"],"compute_nodes":["n1","n2"],
		"models":[{"node":"n1","model":"m1","in_per_k":1},{"node":"n2","model":"m2"}],
		"fallback_chain":["p1","p2"],"budget":{"ceiling_usd":5,"hours":24,"peer_window":["peer1"]}}`
	// Every list and nested value of the entry, with different contents.
	const changes = `"roles":["verification"],"tags":["z"],"auto_tags":["y"],"compute_nodes":["n9"],
		"models":[{"node":"n9","model":"m9","in_per_k":9}],"fallback_chain":["p9"]`

	for name, body := range map[string]string{
		"unknown use":                `{"uses":["task","bogus"]}`,
		"unknown verification mode":  `{"uses":["task"],` + changes + `,"verification_mode":"bogus"}`,
		"unknown billing mode":       `{"uses":["task"],` + changes + `,"billing_mode":"bogus"}`,
		"bad budget":                 `{"uses":["task"],` + changes + `,"budget":{"ceiling_usd":-1,"hours":1}}`,
		"name does not match path":   `{"uses":["task"],` + changes + `,"name":"someone-else"}`,
		"wrong type after the lists": `{"uses":["task"],` + changes + `,"timeout_seconds":"soon"}`,
		"unknown plan tier":          `{"uses":["task"],` + changes + `,"plan_tier":"bogus"}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := newLLMServer(t)
			path := filepath.Join(t.TempDir(), "llms.json")
			reg, err := inference.NewRegistryFromFile(path)
			if err != nil {
				t.Fatal(err)
			}
			srv.inferenceReg = reg
			do := func(method, p, body string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				srv.handleLLMs(w, httptest.NewRequest(method, p, strings.NewReader(body)))
				return w
			}
			if w := do(http.MethodPost, "/api/llms", entry); w.Code != http.StatusOK {
				t.Fatalf("add: %d %s", w.Code, w.Body.String())
			}
			want := storedJSON(t, reg, "u")

			if w := do(http.MethodPut, "/api/llms/u", body); w.Code != http.StatusBadRequest {
				t.Fatalf("update: status %d %s, want it refused with 400", w.Code, w.Body.String())
			}
			if got := storedJSON(t, reg, "u"); got != want {
				t.Errorf("the refused update changed the stored entry\n got %s\nwant %s", got, want)
			}
			if err := inference.CheckUse(reg, "u", inference.UseTask); !inference.IsUseRefused(err) {
				t.Errorf("task work after the refused update: %v, want it still refused", err)
			}

			// Any later save writes the whole registry.
			if w := do(http.MethodPost, "/api/llms", `{"name":"other","kind":"ollama"}`); w.Code != http.StatusOK {
				t.Fatalf("add other: %d %s", w.Code, w.Body.String())
			}
			again, err := inference.NewRegistryFromFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := storedJSON(t, again, "u"); got != want {
				t.Errorf("after a reload from the file\n got %s\nwant %s", got, want)
			}
		})
	}
}
