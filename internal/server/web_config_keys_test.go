// The two key lists the web app's node test checks against (web/app-config-write-keys.test.js)
// are true of the real handler: every "stored" key is accepted, every "unstored" key is refused.

package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

func TestWebConfigKeys_ListsMatchTheHandler(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "web_config_keys.json"))
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Stored   []string          `json:"stored"`
		Unstored map[string]string `json:"unstored"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Stored) == 0 || len(list.Unstored) == 0 {
		t.Fatalf("empty list: %d stored, %d unstored", len(list.Stored), len(list.Unstored))
	}

	// The same two steps handlePutConfig takes to fill unknown_keys, without the
	// value checks that would refuse the placeholder value first.
	refusedAsUnknown := func(key string) bool {
		patch := map[string]any{key: "1"}
		if err := expandAttemptCostDottedKeys(patch, nil); err != nil {
			return true
		}
		_, unknown := applyConfigPatchReport(config.DefaultConfig(), patch)
		return len(unknown) > 0
	}
	for _, k := range list.Stored {
		if refusedAsUnknown(k) {
			t.Errorf("%s is listed as stored, but the daemon has no such setting", k)
		}
	}
	for k := range list.Unstored {
		if !refusedAsUnknown(k) {
			t.Errorf("%s is listed as unstored, but the daemon accepts it now: move it to stored", k)
		}
	}
}
