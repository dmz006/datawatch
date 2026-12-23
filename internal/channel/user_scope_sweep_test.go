package channel

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func writeUserMCP(t *testing.T, home, body string) string {
	t.Helper()
	path := filepath.Join(home, ".mcp.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func userMCPDoc(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func assertUserMCPUntouched(t *testing.T, path, body string) {
	t.Helper()
	removed, err := RemoveStaleUserEntry(filepath.Dir(path))
	if removed || err != nil {
		t.Errorf("RemoveStaleUserEntry = %v, %v, want false, nil", removed, err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != body {
		t.Errorf("file changed:\n%s\nwant:\n%s", got, body)
	}
}

// Source: docs/howto/mcp-tools.md, "Common pitfalls": the daemon removes its own stale `datawatch` entry and never touches other servers
func TestRemoveStaleUserEntry_RemovesOnlyAStaleOwnEntry(t *testing.T) {
	home := t.TempDir()
	gone := jsonOf(t, filepath.Join(home, "gone", "channel.js"))
	other := `{"command":"/bin/tool","args":["--a","b<c>&d"],"env":{"KEY":"v a l","N":"2"},"extra":9007199254740993}`
	cases := map[string]string{
		"with another server": `{"keep":true,"mcpServers":{"datawatch":{"command":"node","args":[` + gone + `]},"other":` + other + `}}`,
		"alone":               `{"mcpServers":{"datawatch":{"command":"node","args":[` + gone + `]}}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := writeUserMCP(t, t.TempDir(), body)
			before := userMCPDoc(t, path)
			removed, err := RemoveStaleUserEntry(filepath.Dir(path))
			if !removed || err != nil {
				t.Fatalf("RemoveStaleUserEntry = %v, %v, want true, nil", removed, err)
			}
			delete(before["mcpServers"].(map[string]any), "datawatch")
			if got, want := jsonOf(t, userMCPDoc(t, path)), jsonOf(t, before); got != want {
				t.Errorf("file = %s, want %s", got, want)
			}
		})
	}
}

// Source: docs/howto/mcp-tools.md, "Common pitfalls": a stale entry is one that runs a `.js` bridge whose file no longer exists
func TestRemoveStaleUserEntry_KeepsALiveJSBridgeEntry(t *testing.T) {
	home := t.TempDir()
	js := filepath.Join(home, "channel.js")
	if err := os.WriteFile(js, []byte("//"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := `{"mcpServers":{"datawatch":{"command":"node","args":[` + jsonOf(t, js) + `]}}}`
	assertUserMCPUntouched(t, writeUserMCP(t, home, body), body)
}

// Source: docs/howto/mcp-tools.md, "Common pitfalls": only an entry that runs a `.js` bridge can be stale
func TestRemoveStaleUserEntry_KeepsAGoBridgeEntry(t *testing.T) {
	for name, body := range map[string]string{
		"no args":        `{"mcpServers":{"datawatch":{"command":"/gone/datawatch-channel","args":[]}}}`,
		"non-js arg":     `{"mcpServers":{"datawatch":{"command":"datawatch","args":["mcp"]}}}`,
		"no args at all": `{"mcpServers":{"datawatch":{"command":"/gone/datawatch-channel"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			assertUserMCPUntouched(t, writeUserMCP(t, t.TempDir(), body), body)
		})
	}
}

// Source: docs/howto/mcp-tools.md, "Common pitfalls": the daemon never writes that file except to remove its own stale entry
func TestRemoveStaleUserEntry_MissingOrInvalidFileIsLeftAlone(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		home := t.TempDir()
		removed, err := RemoveStaleUserEntry(home)
		if removed || err != nil {
			t.Errorf("RemoveStaleUserEntry = %v, %v, want false, nil", removed, err)
		}
		if _, err := os.Lstat(filepath.Join(home, ".mcp.json")); !os.IsNotExist(err) {
			t.Errorf("file exists after the call: %v", err)
		}
	})
	for name, body := range map[string]string{
		"invalid JSON": `{"mcpServers":{"datawatch":`,
		"key twice":    `{"mcpServers":{"datawatch":{"command":"node","args":["/gone/channel.js"]}},"a":1,"a":2}`,
	} {
		t.Run(name, func(t *testing.T) {
			assertUserMCPUntouched(t, writeUserMCP(t, t.TempDir(), body), body)
		})
	}
	t.Run("unreadable", func(t *testing.T) {
		home := t.TempDir()
		if err := os.Mkdir(filepath.Join(home, ".mcp.json"), 0o700); err != nil {
			t.Fatal(err)
		}
		removed, err := RemoveStaleUserEntry(home)
		if removed || err != nil {
			t.Errorf("RemoveStaleUserEntry = %v, %v, want false, nil", removed, err)
		}
	})
}

// Source: docs/howto/mcp-tools.md, "Common pitfalls": the daemon never writes that file except to remove its own stale entry
func TestRemoveStaleUserEntry_NeverWritesAnEntry(t *testing.T) {
	for name, body := range map[string]string{
		"other server only": `{"mcpServers":{"other":{"command":"/bin/tool","args":[]}}}`,
		"no servers":        `{"keep":true}`,
		"empty file":        ``,
	} {
		t.Run(name, func(t *testing.T) {
			assertUserMCPUntouched(t, writeUserMCP(t, t.TempDir(), body), body)
		})
	}
}
